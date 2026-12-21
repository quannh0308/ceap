package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"slices"
	"strings"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

const (
	ModePlan   = "plan"
	ModeApply  = "apply"
	ModeRevert = "revert"
	ModeDryRun = "dryrun"
)

type options struct {
	stage, mode, only, out string
	maxLearns              int
}

// Report is what one run read, checked and wrote.
type Report struct {
	Mode     string     `json:"mode"`
	At       string     `json:"at"`
	Entries  []Entry    `json:"entries"`
	Compile  []string   `json:"compileProblems"`
	Results  []Result   `json:"results,omitempty"`
	Writes   int        `json:"writes"`
	Left     []Left     `json:"left"`
	DryRun   DryRun     `json:"dryRun"`
	Arms     []ArmCheck `json:"arms"`
	Families []string   `json:"families"`
	Switch   []Switch   `json:"oldSchedules"`
}

// Switch says whether the old schedule of a migrated model may be removed: only after two green recipe runs.
type Switch struct {
	RecipeID  string `json:"recipeId"`
	GreenRuns int    `json:"greenRuns"`
	Remove    bool   `json:"remove"`
}

func parseFlags(args []string) (options, error) {
	fs := flag.NewFlagSet("recipemigrate", flag.ContinueOnError)
	var o options
	fs.StringVar(&o.stage, "stage", "dev", "stage")
	fs.StringVar(&o.mode, "mode", ModePlan, "plan, apply, revert or dryrun")
	fs.StringVar(&o.only, "only", "", "comma-separated recipe ids to limit apply or revert to")
	fs.StringVar(&o.out, "out", "", "write the JSON report to this file")
	fs.IntVar(&o.maxLearns, "max-learns", 500, "learn runs to read, newest first")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if !slices.Contains([]string{ModePlan, ModeApply, ModeRevert, ModeDryRun}, o.mode) {
		return o, fmt.Errorf("mode %q: must be plan, apply, revert or dryrun", o.mode)
	}
	return o, nil
}

func selected(entries []Entry, only string) []Entry {
	if only == "" {
		return entries
	}
	ids := strings.Split(only, ",")
	var out []Entry
	for i := range entries {
		if slices.Contains(ids, entries[i].RecipeID) {
			out = append(out, entries[i])
		}
	}
	return out
}

// Run reads the inventory, checks that every recipe compiles back, and in apply or revert mode writes it or puts it back.
func Run(ctx context.Context, rd *Reader, m *Migrator, o options, now time.Time, w io.Writer) (Report, error) {
	inv, err := rd.Read(ctx)
	if err != nil {
		return Report{}, err
	}
	rep := Report{Mode: o.mode, At: now.Format(time.RFC3339), Entries: inv.Entries, Left: inv.Left}
	rep.Compile, rep.Families = checkEntries(inv.Entries)
	actions, err := rd.ReadActions(ctx)
	if err != nil {
		return rep, err
	}
	rep.DryRun, rep.Arms = RunDryRun(actions, inv.Entries, now), CheckArms(actions, inv.Entries)
	if len(rep.Compile) > 0 && o.mode == ModeApply {
		return rep, errors.New("a recipe does not compile back to its source; nothing written")
	}
	if o.mode == ModeApply || o.mode == ModeRevert {
		if err := writeEntries(ctx, m, o, selected(inv.Entries, o.only), &rep, w); err != nil {
			return rep, err
		}
	}
	fmt.Fprintf(w, "entries %d, families %d, compile problems %d, writes %d, left %d, dry run: %d scoped, %d would defer\n",
		len(rep.Entries), len(rep.Families), len(rep.Compile), rep.Writes, len(rep.Left), rep.DryRun.Scoped, rep.DryRun.Deferred)
	return rep, nil
}

func checkEntries(entries []Entry) (problems, families []string) {
	problems = []string{}
	seen := map[string]bool{}
	for i := range entries {
		seen[entries[i].Family] = true
		if err := CompileBack(&entries[i]); err != nil {
			problems = append(problems, err.Error())
		}
	}
	return problems, slices.Sorted(slices.Values(mapKeys(seen)))
}

func writeEntries(ctx context.Context, m *Migrator, o options, entries []Entry, rep *Report, w io.Writer) error {
	for i := range entries {
		e := &entries[i]
		write := m.Revert
		if o.mode == ModeApply {
			write = m.Migrate
		}
		res, err := write(ctx, e)
		if err != nil {
			return fmt.Errorf("%s: %w", e.RecipeID, err)
		}
		rep.Results = append(rep.Results, res)
		rep.Writes += res.Writes
		fmt.Fprintf(w, "%-44s %-22s %-10s %d  %s\n", res.RecipeID, res.Shape, res.Step, res.Writes, res.Words)
		if o.mode != ModeApply {
			continue
		}
		green, err := m.GreenRuns(ctx, e.RecipeID)
		if err != nil {
			return err
		}
		rep.Switch = append(rep.Switch, Switch{RecipeID: e.RecipeID, GreenRuns: green, Remove: green >= 2})
	}
	return nil
}

func main() {
	o, err := parseFlags(os.Args[1:])
	if err != nil {
		log.Fatal(err)
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatal(err)
	}
	who, err := sts.NewFromConfig(cfg).GetCallerIdentity(ctx, &sts.GetCallerIdentityInput{})
	if err != nil {
		log.Fatal(err)
	}
	account := *who.Account
	table, bucket := "ceap-"+o.stage+"-state", fmt.Sprintf("ceap-%s-artifacts-%s", o.stage, account)
	db, objects := dynamodb.NewFromConfig(cfg), s3.NewFromConfig(cfg)
	rd := &Reader{DB: db, Flows: sfn.NewFromConfig(cfg), Table: table, MaxLearns: o.maxLearns,
		LearnFlow: fmt.Sprintf("arn:aws:states:%s:%s:stateMachine:ceap-%s-brainlearn", cfg.Region, account, o.stage)}
	m := &Migrator{Store: mr.NewStore(db, objects, table, bucket), DB: db, Objects: objects, Table: table, Bucket: bucket}
	rep, err := Run(ctx, rd, m, o, time.Now().UTC(), os.Stdout)
	if o.out != "" {
		raw, _ := json.MarshalIndent(rep, "", "  ")
		if werr := os.WriteFile(o.out, raw, 0o600); werr != nil {
			log.Print(werr)
		}
	}
	if err != nil {
		log.Fatal(err)
	}
}
