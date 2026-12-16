package result

import (
	"context"
	"errors"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	KindJobState   = "job_state"
	GlueSucceeded  = "SUCCEEDED"
	ArgActionID    = "--ceap_action_id"
	ArgRunID       = "--ceap_run_id"
	SourceGlue     = "glue"
	dayLayoutShort = "2006-01-02"
)

var (
	ErrNotCeapRun = errors.New("the job run was not started by ceap")
	endStates     = map[string]bool{"SUCCEEDED": true, "FAILED": true, "TIMEOUT": true, "STOPPED": true, "ERROR": true}
)

type GlueStateChange struct {
	JobName  string `json:"jobName"`
	JobRunID string `json:"jobRunId"`
	State    string `json:"state"`
}

type JobArguments interface {
	ReadRunArguments(ctx context.Context, job, jobRunID string) (map[string]string, error)
}

type AttemptMover interface {
	LatestAttempt(ctx context.Context, program, subject string) (store.FixAttempt, bool, error)
	MoveAttempt(ctx context.Context, a store.FixAttempt, fromState, fromStartedAt string) (bool, error)
}

type SlotReleaser interface {
	ReleaseRunningSlot(ctx context.Context, day string) error
}

type JobDeps struct {
	Deps
	Jobs     JobArguments
	Attempts AttemptMover
	Slots    SlotReleaser
}

func CaptureJobState(ctx context.Context, deps JobDeps, ev GlueStateChange) (store.Result, error) {
	if !endStates[ev.State] {
		return store.Result{}, nil
	}
	args, err := deps.Jobs.ReadRunArguments(ctx, ev.JobName, ev.JobRunID)
	if err != nil {
		return store.Result{}, err
	}
	if args[ArgActionID] == "" || args[ArgRunID] == "" {
		return store.Result{}, fmt.Errorf("job run %s: %w", ev.JobRunID, ErrNotCeapRun)
	}
	a, err := deps.Actions.GetAction(ctx, args[ArgRunID], args[ArgActionID])
	if err != nil {
		return store.Result{}, err
	}
	closed, err := closeAttempt(ctx, deps, a, ev)
	if err != nil || !closed {
		return store.Result{}, err
	}
	now := deps.Now()
	if err := storeResult(ctx, deps.Deps, &a, KindJobState, ev.State, SourceGlue, now); err != nil {
		return store.Result{}, err
	}
	return store.Result{RunID: a.RunID, ActionID: a.ActionID, ResultID: a.ActionID, Kind: KindJobState, Answer: ev.State, Source: SourceGlue}, nil
}

func closeAttempt(ctx context.Context, deps JobDeps, a store.Action, ev GlueStateChange) (bool, error) {
	latest, found, err := deps.Attempts.LatestAttempt(ctx, a.ProgramID, a.Subject)
	if err != nil {
		return false, err
	}
	if !found || latest.JobRunID != ev.JobRunID || latest.State != store.FixRunning {
		return false, nil
	}
	next := latest
	next.State = store.FixFailed
	if ev.State == GlueSucceeded {
		next.State = store.FixSucceeded
	}
	moved, err := deps.Attempts.MoveAttempt(ctx, next, store.FixRunning, store.FormatStartedAt(latest.StartedAt))
	if err != nil || !moved {
		return false, err
	}
	return true, deps.Slots.ReleaseRunningSlot(ctx, latest.StartedAt.UTC().Format(dayLayoutShort))
}
