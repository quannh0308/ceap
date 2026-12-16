package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

const (
	statusAwaitingApproval = "awaiting_approval"
	decisionApprove        = "approve"
	decisionReject         = "reject"
)

type liveAPI interface {
	previewAPI
	StartRun(ctx context.Context, id string, req gen.PreviewRequest) (gen.RunAccepted, error)
	ApproveRun(ctx context.Context, runID, decision string) (gen.RunApproval, error)
}

type runFlags struct {
	stage, day string
	version    int
	reject     bool
	args       []string
}

func parseRunFlags(args []string) (runFlags, error) {
	var f runFlags
	fs := flag.NewFlagSet("run", flag.ContinueOnError)
	fs.StringVar(&f.stage, "stage", "", "stage name")
	fs.StringVar(&f.day, "day", "", "run day yyyy-mm-dd; today in UTC by default")
	fs.IntVar(&f.version, "version", 0, "program version; the latest by default")
	fs.BoolVar(&f.reject, "reject", false, "reject the run instead of approving it")
	for len(args) > 0 {
		if err := fs.Parse(args); err != nil {
			return f, fmt.Errorf("parse flags: %w", err)
		}
		if args = fs.Args(); len(args) > 0 {
			f.args, args = append(f.args, args[0]), args[1:]
		}
	}
	return f, config.ValidateStage(f.stage)
}

func openAPI(ctx context.Context, stage string) (*client.API, error) {
	endpoint, tokens, err := openSession(ctx, stage)
	if err != nil {
		return nil, err
	}
	return client.NewAPI(http.DefaultClient, endpoint.APIURL, tokens.IDToken)
}

func runLive(ctx context.Context, args []string) int {
	if len(args) == 0 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	f, err := parseRunFlags(args[1:])
	if err != nil || len(f.args) != 1 {
		fmt.Fprintln(os.Stderr, usage)
		return 2
	}
	api, err := openAPI(ctx, f.stage)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return dispatchRun(ctx, api, args[0], f, os.Stdout, os.Stderr)
}

func dispatchRun(ctx context.Context, api liveAPI, command string, f runFlags, stdout, stderr io.Writer) int {
	switch command {
	case "start":
		return startLiveRun(ctx, api, f.args[0], f.version, f.day, dataset.SleepContext, stdout, stderr)
	case "approve":
		decision := decisionApprove
		if f.reject {
			decision = decisionReject
		}
		return approveLiveRun(ctx, api, f.args[0], decision, dataset.SleepContext, stdout, stderr)
	case "status":
		return printRunStatus(ctx, api, f.args[0], stdout, stderr)
	}
	fmt.Fprintln(stderr, usage)
	return 2
}

func startLiveRun(ctx context.Context, api liveAPI, id string, version int, day string, sleep func(context.Context, time.Duration) error, stdout, stderr io.Writer) int {
	req := gen.PreviewRequest{}
	if day != "" {
		req.RunDay = &day
	}
	if version > 0 {
		req.Version = &version
	}
	started, err := api.StartRun(ctx, id, req)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if started.Status == statusAwaitingApproval {
		fmt.Fprintf(stdout, "%s %s\n", statusAwaitingApproval, started.RunId)
		fmt.Fprintf(stderr, "a person approves the first live run of a program version: ceap run approve %s --stage <stage>\n", started.RunId)
		return 0
	}
	fmt.Fprintf(stderr, "live run %s started\n", started.RunId)
	return finishLiveRun(ctx, api, started.RunId, sleep, stdout, stderr)
}

func approveLiveRun(ctx context.Context, api liveAPI, runID, decision string, sleep func(context.Context, time.Duration) error, stdout, stderr io.Writer) int {
	decided, err := api.ApproveRun(ctx, runID, decision)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	at := decided.ApprovedAt.UTC().Format(time.RFC3339)
	if decision == decisionReject {
		fmt.Fprintf(stdout, "run %s rejected by %s at %s\n", decided.RunId, decided.ApprovedBy, at)
		return 0
	}
	fmt.Fprintf(stderr, "run %s approved by %s at %s\n", decided.RunId, decided.ApprovedBy, at)
	return finishLiveRun(ctx, api, runID, sleep, stdout, stderr)
}

func printRunStatus(ctx context.Context, api liveAPI, runID string, stdout, stderr io.Writer) int {
	run, err := api.FetchRun(ctx, runID)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	printRunLines(stdout, run)
	return 0
}

func printRunLines(w io.Writer, run gen.Run) {
	fmt.Fprintf(w, "program %s v%d, %s run %s on run day %s, %s\n", run.ProgramId, run.ProgramVersion, run.Mode, run.RunId, run.RunDay, run.Status)
	if run.ApprovedBy != nil {
		fmt.Fprintf(w, "approved by %s\n", *run.ApprovedBy)
	}
	if c := run.Counts; c != nil {
		fmt.Fprintf(w, "gaps %s, none %s, allowed %s, deferred %s, executed %s, failed %s, answered %s\n",
			formatCount(c.Gaps), formatCount(c.None), formatCount(c.Allowed), formatCount(c.Deferred),
			formatCount(c.Executed), formatCount(c.Failed), formatCount(c.Answered))
	}
	if run.Autofill != nil {
		fmt.Fprintln(w, formatAutofill(*run.Autofill))
	}
}

func finishLiveRun(ctx context.Context, api liveAPI, runID string, sleep func(context.Context, time.Duration) error, stdout, stderr io.Writer) int {
	run, err := waitForRun(ctx, api, runID, sleep)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	printRunLines(stdout, run)
	return 0
}

func formatAutofill(a gen.AutofillSummary) string {
	fills := 0
	for _, n := range a.Fills {
		fills += n
	}
	filled, correct := 0, 0
	for _, m := range a.Masked {
		filled, correct = filled+m.Filled, correct+m.Correct
	}
	accuracy := "n/a"
	if filled > 0 {
		accuracy = fmt.Sprintf("%.2f", float64(correct)/float64(filled))
	}
	return fmt.Sprintf("auto_fill (>= %.2f)  %s fills, masked accuracy %s", a.MinConfidence, formatCount(fills), accuracy)
}

func formatEnrich(e gen.EnrichSummary) string {
	filled, correct := 0, 0
	for _, m := range e.Masked {
		filled, correct = filled+m.Filled, correct+m.Correct
	}
	accuracy := "n/a"
	if filled > 0 {
		accuracy = fmt.Sprintf("%.2f", float64(correct)/float64(filled))
	}
	return fmt.Sprintf("enrich (>= %.2f)  %d calls, %d fills, masked accuracy %s, spent $%.4f, a real run about $%.4f, cap $%.2f a day",
		e.MinConfidence, e.Calls, e.Fills, accuracy, e.SpentUsd, e.EstimatedUsd, e.CapUsd)
}
