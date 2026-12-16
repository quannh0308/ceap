package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	smtypes "github.com/aws/aws-sdk-go-v2/service/secretsmanager/types"

	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type options struct {
	stage, table, pool, name string
	dryRun, models           bool
}

type secrets interface {
	GetSecretValue(ctx context.Context, in *secretsmanager.GetSecretValueInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.GetSecretValueOutput, error)
	CreateSecret(ctx context.Context, in *secretsmanager.CreateSecretInput, opts ...func(*secretsmanager.Options)) (*secretsmanager.CreateSecretOutput, error)
}

func rootSecretName(stage string) string {
	return "ceap/" + stage + "/unit/" + org.RootUnit + "/owner-webhook"
}

// copySecret copies the chosen channel's webhook secret to the root unit's name; the old secret stays where it is.
func copySecret(ctx context.Context, sm secrets, from, to string) error {
	got, err := sm.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{SecretId: aws.String(from)})
	if err != nil {
		return fmt.Errorf("read secret %s: %w", from, err)
	}
	_, err = sm.CreateSecret(ctx, &secretsmanager.CreateSecretInput{Name: aws.String(to), SecretBinary: got.SecretBinary, SecretString: got.SecretString})
	var exists *smtypes.ResourceExistsException
	if err != nil && !errors.As(err, &exists) {
		return fmt.Errorf("copy secret to %s: %w", to, err)
	}
	return nil
}

func printList(w io.Writer, title string, items []string) {
	fmt.Fprintf(w, "%s: %d\n", title, len(items))
	for _, it := range items {
		fmt.Fprintf(w, "  - %s\n", it)
	}
}

func printPlan(w io.Writer, p *org.Plan) {
	byKind := map[string][]string{}
	for _, o := range p.Owners {
		byKind[o.Kind] = append(byKind[o.Kind], o.ID)
	}
	fmt.Fprintf(w, "organization %q, root unit %s\n", p.Org.Name, p.Root.ID)
	kinds := []string{"dataset", "program", "model", "memo", "report"}
	for _, k := range kinds {
		fmt.Fprintf(w, "owner items, %s: %d (%s)\n", k, len(byKind[k]), strings.Join(byKind[k], ", "))
	}
	fmt.Fprintf(w, "owner items, total: %d\n", len(p.Owners))
	printList(w, "future admins of the root unit (approvers group)", p.Admins)
	printList(w, "future scientists of the root unit", p.Scientists)
	printList(w, "rights a scientist loses (need approve after the move)", org.ScientistLoses)
	fmt.Fprintf(w, "root unit data owner channel: %s %s\n", p.RootChannel.Kind, p.RootChannel.URL)
	printList(w, "datasets whose data owner channel differs (kept as set before units)", p.Overrides)
}

func printCounts(w io.Writer, c org.Counts) {
	for _, k := range []string{"unit", "owner", "person", "member", "org", "mode"} {
		fmt.Fprintf(w, "%s: wrote %d, already there %d\n", k, c.Written[k], c.Kept[k])
	}
}

func run(ctx context.Context, w io.Writer, db tableReader, idp poolReader, sm secrets, rec org.MoveWriter, o options) error {
	c, err := readCensus(ctx, db, idp, o.table, o.pool)
	if err != nil {
		return err
	}
	p, err := org.PlanRootMove(c, o.name, time.Now())
	if err != nil {
		return err
	}
	if p.RootChannel.SecretName != "" {
		p.Root.SetChannel(&org.Channel{Kind: p.RootChannel.Kind, URL: p.RootChannel.URL, SecretName: rootSecretName(o.stage)})
	}
	printPlan(w, &p)
	if o.dryRun {
		fmt.Fprintln(w, "dry run: nothing was written")
		return nil
	}
	if p.RootChannel.SecretName != "" {
		if err := copySecret(ctx, sm, p.RootChannel.SecretName, rootSecretName(o.stage)); err != nil {
			return err
		}
	}
	counts, err := org.ApplyRootMove(ctx, rec, p)
	printCounts(w, counts)
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "check passed: every object has an owner item and every pool user has a role; the stage is in mode log")
	return nil
}

func readOptions(args []string) (options, error) {
	fs := flag.NewFlagSet("orgmove", flag.ContinueOnError)
	var o options
	fs.StringVar(&o.stage, "stage", "", "the stage, for example dev")
	fs.StringVar(&o.pool, "pool", "", "the stage's user pool id")
	fs.StringVar(&o.table, "table", "", "the state table; default ceap-<stage>-state")
	fs.StringVar(&o.name, "name", "", "the organization's name; default Your organization")
	fs.BoolVar(&o.dryRun, "dry-run", false, "print what the move would write and write nothing")
	fs.BoolVar(&o.models, "models", false, "only write the missing owner items of models with a version")
	if err := fs.Parse(args); err != nil {
		return o, err
	}
	if o.stage == "" || o.pool == "" && !o.models {
		return o, errors.New("--stage and --pool are required")
	}
	if o.table == "" {
		o.table = "ceap-" + o.stage + "-state"
	}
	return o, nil
}

func main() {
	o, err := readOptions(os.Args[1:])
	if err != nil {
		log.Fatalf("orgmove: %v", err)
	}
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("orgmove: %v", err)
	}
	db := dynamodb.NewFromConfig(cfg)
	if o.models {
		err = backfillModels(ctx, os.Stdout, db, store.NewOrgs(db, o.table), o.table, o.dryRun)
	} else {
		err = run(ctx, os.Stdout, db, cognitoidentityprovider.NewFromConfig(cfg), secretsmanager.NewFromConfig(cfg), store.NewOrgs(db, o.table), o)
	}
	if err != nil {
		log.Fatalf("orgmove: %v", err)
	}
}
