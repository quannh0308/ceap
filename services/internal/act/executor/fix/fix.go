package fix

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	Kind           = "fix"
	StuckAfter     = 5 * time.Minute
	ActionIDArg    = "--ceap_action_id"
	RunIDArg       = "--ceap_run_id"
	UnitArg        = "--unit"
	subjectMarker  = "{{subject}}"
	startingStatus = store.FixStarting
)

var ErrStartInProgress = errors.New("another executor is starting this attempt")

type JobRunner interface {
	StartJobRun(ctx context.Context, job string, args map[string]string) (string, error)
	FindRunByAction(ctx context.Context, job, actionID string) (string, bool, error)
}

type AttemptStore interface {
	CreateAttempt(ctx context.Context, a store.FixAttempt) (store.FixAttempt, bool, error)
	MoveAttempt(ctx context.Context, a store.FixAttempt, fromState, fromStartedAt string) (bool, error)
}

type Action struct {
	Program, Subject, ActionID, RunID, Job, Unit string
	Attempt                                      int
	Arguments                                    map[string]string
}

func RenderArguments(tmpl map[string]string, at store.FixAttempt, unit string) map[string]string {
	args := make(map[string]string, len(tmpl)+3)
	for k, v := range tmpl {
		args[k] = strings.ReplaceAll(v, subjectMarker, at.Subject)
	}
	args[ActionIDArg], args[RunIDArg] = at.ActionID, at.RunID
	if unit != "" {
		args[UnitArg] = unit
	}
	return args
}

func RunFix(ctx context.Context, db AttemptStore, jobs JobRunner, a Action, now time.Time) (string, error) {
	want := store.FixAttempt{
		Program: a.Program, Subject: a.Subject, Attempt: a.Attempt, ActionID: a.ActionID, RunID: a.RunID,
		Job: a.Job, State: startingStatus, StartedAt: now,
	}
	got, created, err := db.CreateAttempt(ctx, want)
	if err != nil {
		return "", fmt.Errorf("fix %s attempt %d: %w", a.Subject, a.Attempt, err)
	}
	if created {
		return startRun(ctx, db, jobs, want, a, store.FormatStartedAt(now))
	}
	if got.JobRunID != "" {
		return got.JobRunID, nil
	}
	if now.Sub(got.StartedAt) < StuckAfter {
		return "", fmt.Errorf("fix %s attempt %d: %w", a.Subject, a.Attempt, ErrStartInProgress)
	}
	return recoverStuck(ctx, db, jobs, got, a, now)
}

func recoverStuck(ctx context.Context, db AttemptStore, jobs JobRunner, got store.FixAttempt, a Action, now time.Time) (string, error) {
	taken := got
	taken.StartedAt = now
	moved, err := db.MoveAttempt(ctx, taken, startingStatus, store.FormatStartedAt(got.StartedAt))
	if err != nil {
		return "", err
	}
	if !moved {
		return "", fmt.Errorf("fix %s attempt %d: %w", a.Subject, a.Attempt, ErrStartInProgress)
	}
	runID, found, err := jobs.FindRunByAction(ctx, got.Job, got.ActionID)
	if err != nil {
		return "", fmt.Errorf("find run of fix %s: %w", got.ActionID, err)
	}
	if !found {
		return startRun(ctx, db, jobs, taken, a, store.FormatStartedAt(now))
	}
	return runID, markRunning(ctx, db, taken, runID, store.FormatStartedAt(now))
}

func startRun(ctx context.Context, db AttemptStore, jobs JobRunner, at store.FixAttempt, a Action, startedAt string) (string, error) {
	runID, err := jobs.StartJobRun(ctx, at.Job, RenderArguments(a.Arguments, at, a.Unit))
	if err != nil {
		return "", fmt.Errorf("start %s for %s: %w", at.Job, at.Subject, err)
	}
	return runID, markRunning(ctx, db, at, runID, startedAt)
}

func markRunning(ctx context.Context, db AttemptStore, at store.FixAttempt, runID, startedAt string) error {
	next := at
	next.State, next.JobRunID = store.FixRunning, runID
	if _, err := db.MoveAttempt(ctx, next, startingStatus, startedAt); err != nil {
		return fmt.Errorf("record run %s for %s: %w", runID, at.Subject, err)
	}
	return nil
}
