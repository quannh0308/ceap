package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/appcall"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/executor/enrich"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/act/executor/handoff"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var ErrNoExecutor = errors.New("the kind has no executor")

const (
	eventTimeout    = "timeout"
	eventJobState   = "job_state"
	onlineRunPrefix = "online-"
)

type executeInput struct {
	RunID     string `json:"runId"`
	Kind      string `json:"kind"`
	ActionID  string `json:"actionId,omitempty"`
	Event     string `json:"event,omitempty"`
	ProgramID string `json:"programId,omitempty"`
	JobName   string `json:"jobName,omitempty"`
	JobRunID  string `json:"jobRunId,omitempty"`
	State     string `json:"state,omitempty"`
	Batch     string `json:"batch,omitempty"`
}

type runReader interface {
	GetRun(ctx context.Context, runID string) (store.Run, error)
}

type proposalReader interface {
	ReadProposalFile(ctx context.Context, runID, kind string) ([]chooser.Proposal, error)
	ReadProposalBatch(ctx context.Context, key string) ([]chooser.Proposal, error)
	ReadIDBatch(ctx context.Context, key string) ([]string, error)
}

type executorReader interface {
	GetExecutorConfig(ctx context.Context, programID, kind string) (store.ExecutorConfig, error)
}

type executeDeps struct {
	runs      runReader
	programs  program.Store
	files     proposalReader
	writer    autofill.FillWriter
	executors executorReader
	ask       ask.Deps
	hold      hold.Deps
	fix       fix.Deps
	route     route.Deps
	handoff   handoff.Deps
	secrets   secretReader
	results   result.Deps
	jobs      result.JobDeps
	apps      appcall.Deps
	catalog   rateLimits
	now       func() time.Time
}

type rateLimits interface {
	FindRateLimit(appID, name string) *app.RateLimit
}

func executeKind(ctx context.Context, deps executeDeps, in executeInput) (any, error) {
	if in.Batch != "" && in.Kind != autofill.Kind && in.Kind != enrich.Kind {
		ids, err := deps.files.ReadIDBatch(ctx, in.Batch)
		if err != nil {
			return nil, err
		}
		ctx = store.WithActionIDs(ctx, ids)
	}
	if in.Event == "" && in.Kind != enrich.Kind && deps.apps.Invoker != nil {
		if sum, handled, err := executeAppKind(ctx, deps, in); handled {
			return sum, err
		}
	}
	switch in.Kind {
	case autofill.Kind, enrich.Kind:
		return executeFills(ctx, deps, in)
	case ask.Kind:
		return executeAskKind(ctx, deps, in)
	case program.KindPriceTest:
		return executePriceTests(ctx, deps, in)
	case hold.Kind:
		return executeHolds(ctx, deps, in)
	case fix.Kind:
		return executeFixes(ctx, deps, in)
	case route.Kind, guidanceKind:
		return executeRoutes(ctx, deps, in)
	case handoff.Kind:
		return executeHandOffs(ctx, deps, in)
	}
	return nil, fmt.Errorf("run %s kind %q: %w", in.RunID, in.Kind, ErrNoExecutor)
}

func readLiveRun(ctx context.Context, runs runReader, runID string) (store.Run, error) {
	run, err := runs.GetRun(ctx, runID)
	if err != nil {
		return store.Run{}, err
	}
	if run.Mode != store.ModeLive {
		return store.Run{}, fmt.Errorf("run %s is a %s run; only live runs execute", run.RunID, run.Mode)
	}
	return run, nil
}

func readAskRun(ctx context.Context, deps executeDeps, in executeInput) (store.Run, error) {
	if in.Event == ask.EventOnline && strings.HasPrefix(in.RunID, onlineRunPrefix) && in.ProgramID != "" {
		return store.Run{RunID: in.RunID, ProgramID: in.ProgramID, Mode: store.ModeLive, RunDay: strings.TrimPrefix(in.RunID, onlineRunPrefix)}, nil
	}
	return readLiveRun(ctx, deps.runs, in.RunID)
}

// executeAskKind sends an ask by place and hour through the route executor and every other ask through the ask one.
func executeAskKind(ctx context.Context, deps executeDeps, in executeInput) (any, error) {
	placed, err := placeAskRun(ctx, deps, in)
	if err != nil {
		return nil, err
	}
	if placed {
		return executeRoutes(ctx, deps, in)
	}
	return executeAsks(ctx, deps, in)
}

func executeAsks(ctx context.Context, deps executeDeps, in executeInput) (ask.Summary, error) {
	run, err := readAskRun(ctx, deps, in)
	if err != nil {
		return ask.Summary{}, err
	}
	cfg, err := deps.executors.GetExecutorConfig(ctx, run.ProgramID, ask.Kind)
	if errors.Is(err, store.ErrExecutorNotConnected) {
		return ask.Summary{RunID: run.RunID, Kind: ask.Kind}, nil
	}
	if err != nil {
		return ask.Summary{}, err
	}
	return ask.ExecuteAsks(ctx, deps.ask, run, cfg)
}

func executeHolds(ctx context.Context, deps executeDeps, in executeInput) (hold.Summary, error) {
	if in.Event == eventTimeout {
		return hold.Summary{RunID: in.RunID, Kind: hold.Kind}, result.CaptureTimeout(ctx, deps.results, in.RunID, in.ActionID)
	}
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return hold.Summary{}, err
	}
	return hold.ExecuteHolds(ctx, deps.hold, run)
}

func executeFills(ctx context.Context, deps executeDeps, in executeInput) (autofill.FillSummary, error) {
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return autofill.FillSummary{}, err
	}
	minConfidence, err := readMinConfidence(ctx, deps.programs, run, in.Kind)
	if err != nil {
		return autofill.FillSummary{}, err
	}
	props, err := readFills(ctx, deps.files, run.RunID, in)
	if err != nil {
		return autofill.FillSummary{}, err
	}
	return autofill.ExecuteFills(ctx, run, props, in.Kind, minConfidence, deps.writer, deps.now())
}

func readFills(ctx context.Context, files proposalReader, runID string, in executeInput) ([]chooser.Proposal, error) {
	if in.Batch != "" {
		return files.ReadProposalBatch(ctx, in.Batch)
	}
	return files.ReadProposalFile(ctx, runID, in.Kind)
}

func readMinConfidence(ctx context.Context, programs program.Store, run store.Run, kind string) (float64, error) {
	v, err := programs.GetProgramVersion(ctx, run.ProgramID, run.ProgramVersion)
	if err != nil {
		return 0, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return 0, fmt.Errorf("program %s version %d: %w", run.ProgramID, run.ProgramVersion, &program.ProblemsError{Problems: problems})
	}
	for i := range b.Spec.Actions {
		a := &b.Spec.Actions[i]
		switch {
		case a.Kind == kind && kind == enrich.Kind:
			return enrich.MinConfidenceOf(*a), nil
		case a.Kind == kind:
			return autofill.MinConfidenceOf(*a), nil
		}
	}
	return autofill.DefaultMinConfidence, nil
}

func executeFixes(ctx context.Context, deps executeDeps, in executeInput) (fix.Summary, error) {
	if in.Event == eventJobState {
		ev := result.GlueStateChange{JobName: in.JobName, JobRunID: in.JobRunID, State: in.State}
		_, err := result.CaptureJobState(ctx, deps.jobs, ev)
		return fix.Summary{RunID: in.RunID, Kind: fix.Kind}, err
	}
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return fix.Summary{}, err
	}
	spec, err := readProgramAction(ctx, deps.programs, run, fix.Kind)
	if errors.Is(err, ErrNoExecutor) {
		return fix.Summary{RunID: run.RunID, Kind: fix.Kind}, nil
	}
	if err != nil {
		return fix.Summary{}, err
	}
	return fix.ExecuteFixes(ctx, deps.fix, run, spec)
}

func readProgramAction(ctx context.Context, programs program.Store, run store.Run, kind string) (program.Action, error) {
	v, err := programs.GetProgramVersion(ctx, run.ProgramID, run.ProgramVersion)
	if err != nil {
		return program.Action{}, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return program.Action{}, fmt.Errorf("program %s version %d: %w", run.ProgramID, run.ProgramVersion, &program.ProblemsError{Problems: problems})
	}
	for i := range b.Spec.Actions {
		if b.Spec.Actions[i].Kind == kind {
			return b.Spec.Actions[i], nil
		}
	}
	return program.Action{}, fmt.Errorf("program %s has no %s action: %w", run.ProgramID, kind, ErrNoExecutor)
}
