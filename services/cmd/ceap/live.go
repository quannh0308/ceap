package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/quannh0308/ceap/services/internal/client"
	"github.com/quannh0308/ceap/services/internal/client/gen"
	"github.com/quannh0308/ceap/services/internal/dataset"
)

const statusAwaitingApproval = "awaiting_approval"

type liveAPI interface {
	previewAPI
	StartRun(ctx context.Context, id string, req gen.PreviewRequest) (gen.RunAccepted, error)
	ApproveRun(ctx context.Context, runID, decision string) (gen.RunApproval, error)
}

func openAPI(ctx context.Context, stage string) (*client.API, error) {
	endpoint, tokens, err := openSession(ctx, stage)
	if err != nil {
		return nil, err
	}
	return client.NewAPI(http.DefaultClient, endpoint.APIURL, tokens.IDToken)
}

func runLive(ctx context.Context, args []string, approve bool) int {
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
	if approve {
		return approveLiveRun(ctx, api, f.args[0], dataset.SleepContext, os.Stdout, os.Stderr)
	}
	return startLiveRun(ctx, api, f.args[0], f.day, dataset.SleepContext, os.Stdout, os.Stderr)
}

func startLiveRun(ctx context.Context, api liveAPI, id, day string, sleep func(context.Context, time.Duration) error, stdout, stderr io.Writer) int {
	req := gen.PreviewRequest{}
	if day != "" {
		req.RunDay = &day
	}
	started, err := api.StartRun(ctx, id, req)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	if started.Status == statusAwaitingApproval {
		fmt.Fprintf(stdout, "%s %s\n", statusAwaitingApproval, started.RunId)
		fmt.Fprintf(stderr, "a person approves the first live run of a program version: ceap approve %s --stage <stage>\n", started.RunId)
		return 0
	}
	fmt.Fprintf(stderr, "live run %s started\n", started.RunId)
	return finishLiveRun(ctx, api, started.RunId, sleep, stdout, stderr)
}

func approveLiveRun(ctx context.Context, api liveAPI, runID string, sleep func(context.Context, time.Duration) error, stdout, stderr io.Writer) int {
	approved, err := api.ApproveRun(ctx, runID, "approve")
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stderr, "run %s approved by %s at %s\n", approved.RunId, approved.ApprovedBy, approved.ApprovedAt.UTC().Format(time.RFC3339))
	return finishLiveRun(ctx, api, runID, sleep, stdout, stderr)
}

func finishLiveRun(ctx context.Context, api liveAPI, runID string, sleep func(context.Context, time.Duration) error, stdout, stderr io.Writer) int {
	run, err := waitForRun(ctx, api, runID, sleep)
	if err != nil {
		fmt.Fprintln(stderr, err)
		return 1
	}
	fmt.Fprintf(stdout, "program %s v%d, live run %s on run day %s, %s\n", run.ProgramId, run.ProgramVersion, run.RunId, run.RunDay, run.Status)
	if run.Autofill != nil {
		fmt.Fprintln(stdout, formatAutofill(*run.Autofill))
	}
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
