package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	pollEvery  = 5 * time.Second
	maxPolls   = 420
	labelWidth = 26
)

var errRunFailed = errors.New("the run failed")

type previewAPI interface {
	StartPreview(ctx context.Context, id string, req gen.PreviewRequest) (gen.RunAccepted, error)
	FetchRun(ctx context.Context, id string) (gen.Run, error)
	FetchProgram(ctx context.Context, id string, version *int) (gen.ProgramVersion, error)
}

func runPreview(ctx context.Context, args []string) int {
	f, err := parseDatasetFlags(args)
	if err != nil || len(f.args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	api, err := openAPI(ctx, f.stage)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return previewProgram(ctx, api, f.args[0], f.day, dataset.SleepContext, os.Stdout, os.Stderr)
}

func previewProgram(ctx context.Context, api previewAPI, id, day string, sleep func(context.Context, time.Duration) error, stdout, stderr io.Writer) int {
	req := gen.PreviewRequest{}
	if day != "" {
		req.RunDay = &day
	}
	started, err := api.StartPreview(ctx, id, req)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stderr, "dry run %s started\n", started.RunId)
	run, err := waitForRun(ctx, api, started.RunId, sleep)
	if err == nil {
		var v gen.ProgramVersion
		if v, err = api.FetchProgram(ctx, id, &run.ProgramVersion); err == nil {
			printPreview(stdout, run, v)
			return 0
		}
	}
	fmt.Fprintln(stderr, err)
	return 1
}

func waitForRun(ctx context.Context, api previewAPI, runID string, sleep func(context.Context, time.Duration) error) (gen.Run, error) {
	for range maxPolls {
		if err := sleep(ctx, pollEvery); err != nil {
			return gen.Run{}, fmt.Errorf("wait for run %s: %w", runID, err)
		}
		run, err := api.FetchRun(ctx, runID)
		if err != nil {
			return gen.Run{}, err
		}
		switch {
		case run.Status == "running":
			continue
		case run.Status == "succeeded" && run.Preview != nil:
			return run, nil
		case run.Error != nil:
			return gen.Run{}, fmt.Errorf("run %s %s: %s: %s: %w", runID, run.Status, run.Error.Code, run.Error.Message, errRunFailed)
		default:
			return gen.Run{}, fmt.Errorf("run %s ended %s without a preview: %w", runID, run.Status, errRunFailed)
		}
	}
	return gen.Run{}, fmt.Errorf("run %s did not end after %s: %w", runID, pollEvery*maxPolls, errRunFailed)
}

func printPreview(w io.Writer, run gen.Run, v gen.ProgramVersion) {
	spec, _ := program.ParseBundle([]byte(v.SpecYaml), []byte(v.GapsSql))
	p := run.Preview
	unit := spec.Spec.Subject + " values"
	line := func(label, text string) { fmt.Fprintf(w, "%-*s %s\n", labelWidth, label, text) }
	fmt.Fprintf(w, "program %s v%d, dry run on %s v%d (%s rows), run day %s\n",
		run.ProgramId, run.ProgramVersion, v.DatasetId, run.DatasetVersion, formatCount(p.DatasetRows), run.RunDay)
	line("gaps found", fmt.Sprintf("%s gaps, %s %s", formatCount(p.GapsFound), formatCount(p.Subjects), unit))
	line("after eligibility", fmt.Sprintf("%s gaps, %s %s%s", formatCount(p.EligibleGaps), formatCount(p.EligibleSubjects), unit, listReasons(p.NotEligible)))
	fmt.Fprintln(w, "chosen action")
	actions := slices.Concat(spec.Spec.Actions, []program.Action{{Kind: "none"}})
	for i := range actions {
		a := &actions[i]
		line("  "+labelAction(*a), formatCount(p.Proposed[a.Kind])+describeBudget(p.Budget, a.Kind))
	}
	for _, note := range slices.Sorted(maps.Keys(p.Notes)) {
		line("note", fmt.Sprintf("%s proposals are %s", formatCount(p.Notes[note]), note))
	}
	if run.Autofill != nil {
		fmt.Fprintln(w, formatAutofill(*run.Autofill))
	}
	if run.Enrich != nil {
		fmt.Fprintln(w, formatEnrich(*run.Enrich))
	}
	line(fmt.Sprintf("holdout (%g%%)", spec.Spec.Holdout*100), fmt.Sprintf("%s %s, an estimate, no action", formatCount(p.HoldoutEstimate), unit))
	line("estimated cost", describeCost(p.Cost))
	fmt.Fprintln(w, "sample")
	for _, g := range p.Sample {
		proposed := "not eligible"
		if g.Proposed != nil {
			proposed = *g.Proposed
		}
		fmt.Fprintf(w, "  %s %s %s %s\n", g.GapId, g.Subject, g.Field, proposed)
	}
}

func describeCost(c gen.PreviewCost) string {
	text := fmt.Sprintf("$%.2f compute, %d paid API calls", c.Usd, c.PaidApiCalls)
	if c.Online == nil {
		return text
	}
	return text + fmt.Sprintf("; online scoring about $%.2f a month for %s new records", c.Online.UsdPerMonth, formatCount(c.Online.ScoresPerMonth))
}

func labelAction(a program.Action) string {
	switch {
	case a.Kind == "auto_fill" && a.MinConfidence != nil:
		return fmt.Sprintf("auto_fill (>= %.2f)", *a.MinConfidence)
	case a.Kind == "ask" && a.Who != "":
		return "ask " + a.Who
	}
	return a.Kind
}

func listReasons(reasons map[string]int) string {
	var parts []string
	for _, reason := range slices.Sorted(maps.Keys(reasons)) {
		if reasons[reason] > 0 {
			parts = append(parts, fmt.Sprintf("%s %s", formatCount(reasons[reason]), reason))
		}
	}
	if len(parts) == 0 {
		return ""
	}
	return " (not eligible: " + strings.Join(parts, ", ") + ")"
}

func describeBudget(budget []gen.BudgetUse, kind string) string {
	var parts []string
	for _, b := range budget {
		if strings.HasPrefix(b.Key, kind+"s_") || (kind == "hold" && b.Key == "holds_per_day") || (kind == "fix" && b.Key == "job_reruns_per_day") {
			parts = append(parts, fmt.Sprintf(", capped at %g a day by %s, %d days", b.Cap, b.Key, b.DaysNeeded))
		}
	}
	return strings.Join(parts, "")
}

func formatCount(n int) string {
	text := strconv.Itoa(n)
	for i := len(text) - 3; i > 0 && text[i-1] != '-'; i -= 3 {
		text = text[:i] + "," + text[i:]
	}
	return text
}
