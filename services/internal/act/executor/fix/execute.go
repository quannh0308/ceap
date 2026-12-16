package fix

import (
	"context"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	StatusRunning       = "running"
	EventActionExecuted = "ActionExecuted"
)

type ActionStore interface {
	ListRunActions(ctx context.Context, runID string) ([]store.Action, error)
	MoveAction(ctx context.Context, a *store.Action, from string) (bool, error)
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type Attempts interface {
	AttemptStore
	LatestAttempt(ctx context.Context, program, subject string) (store.FixAttempt, bool, error)
}

type Deps struct {
	Actions  ActionStore
	Attempts Attempts
	Jobs     JobRunner
	Events   Publisher
	Owners   org.OwnerReader
	Stage    string
	Now      func() time.Time
}

type Summary struct {
	RunID    string `json:"runId"`
	Kind     string `json:"kind"`
	Executed int    `json:"executed"`
	Failed   int    `json:"failed"`
}

type executed struct {
	RunID     string `json:"runId"`
	ActionID  string `json:"actionId"`
	ProgramID string `json:"programId"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	JobRunID  string `json:"jobRunId"`
	Attempt   int    `json:"attempt"`
}

func NextAttempt(latest store.FixAttempt, found bool) int {
	if !found {
		return 1
	}
	if latest.State == store.FixFailed || latest.State == store.FixSucceeded {
		return latest.Attempt + 1
	}
	return latest.Attempt
}

func ExecuteFixes(ctx context.Context, deps Deps, run store.Run, spec program.Action) (Summary, error) {
	actions, err := deps.Actions.ListRunActions(ctx, run.RunID)
	if err != nil {
		return Summary{}, fmt.Errorf("list fixes of run %s: %w", run.RunID, err)
	}
	sum := Summary{RunID: run.RunID, Kind: Kind}
	for i := range actions {
		a := &actions[i]
		if a.Kind != Kind || a.Status != store.StatusAllowed {
			continue
		}
		if err := executeFix(ctx, deps, *a, spec); err != nil {
			sum.Failed++
			continue
		}
		sum.Executed++
	}
	return sum, nil
}

func executeFix(ctx context.Context, deps Deps, a store.Action, spec program.Action) error {
	latest, found, err := deps.Attempts.LatestAttempt(ctx, a.ProgramID, a.Subject)
	if err != nil {
		return err
	}
	act := Action{
		Program: a.ProgramID, Subject: a.Subject, ActionID: a.ActionID, RunID: a.RunID,
		Job: program.ResolveJob(spec.Job, deps.Stage), Attempt: NextAttempt(latest, found), Arguments: spec.Arguments,
	}
	if deps.Owners != nil {
		if act.Unit, err = org.UnitOf(ctx, deps.Owners, "program", a.ProgramID); err != nil {
			return err
		}
	}
	jobRunID, err := RunFix(ctx, deps.Attempts, deps.Jobs, act, deps.Now().UTC())
	if err != nil {
		return err
	}
	next := a
	next.Status, next.ExecutedAt, next.Attempts, next.Value = StatusRunning, deps.Now().UTC(), act.Attempt, jobRunID
	if _, err := deps.Actions.MoveAction(ctx, &next, store.StatusAllowed); err != nil {
		return fmt.Errorf("move fix %s: %w", a.ActionID, err)
	}
	detail := executed{
		RunID: a.RunID, ActionID: a.ActionID, ProgramID: a.ProgramID, Kind: Kind, Status: StatusRunning,
		JobRunID: jobRunID, Attempt: act.Attempt,
	}
	return deps.Events.Publish(ctx, EventActionExecuted, detail)
}
