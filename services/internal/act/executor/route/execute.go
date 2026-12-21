package route

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	EventActionExecuted = "ActionExecuted"
	ReasonRoutedToday   = "routed_today"
	ReasonFailed        = "delivery_failed"
)

type ActionStore interface {
	ListRunActions(ctx context.Context, runID string) ([]store.Action, error)
	MoveAction(ctx context.Context, a *store.Action, from string) (bool, error)
}

type DayClaims interface {
	ClaimRouteDay(ctx context.Context, program, subject, actionID string, day time.Time) (bool, error)
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type Deps struct {
	Actions ActionStore
	Days    DayClaims
	Senders Senders
	Events  Publisher
	Now     func() time.Time
}

type Summary struct {
	RunID    string `json:"runId"`
	Kind     string `json:"kind"`
	Executed int    `json:"executed"`
	Failed   int    `json:"failed"`
	Skipped  int    `json:"skipped"`
}

type GapDetail struct {
	Reason       string `json:"reason"`
	Rows         string `json:"rows"`
	ExpectedRows string `json:"expected_rows"`
	Message      string `json:"message"`
}

type executed struct {
	RunID     string `json:"runId"`
	ActionID  string `json:"actionId"`
	ProgramID string `json:"programId"`
	Kind      string `json:"kind"`
	Status    string `json:"status"`
	Delivered bool   `json:"delivered"`
	Reason    string `json:"reason,omitempty"`
}

func BuildGap(a store.Action) Gap {
	var d GapDetail
	if err := json.Unmarshal([]byte(a.Value), &d); err != nil {
		d.Reason = a.Value
	}
	return Gap{
		Program: a.ProgramID, RunID: a.RunID, ActionID: a.ActionID, Subject: a.Subject,
		Reason: d.Reason, Rows: d.Rows, ExpectedRows: d.ExpectedRows, Message: d.Message,
	}
}

func ExecuteRoutes(ctx context.Context, deps Deps, run store.Run, cfg Config) (Summary, error) {
	actions, err := deps.Actions.ListRunActions(ctx, run.RunID)
	if err != nil {
		return Summary{}, fmt.Errorf("list routes of run %s: %w", run.RunID, err)
	}
	sum := Summary{RunID: run.RunID, Kind: Kind}
	for i := range actions {
		a := actions[i]
		if a.Kind != Kind || a.Status != store.StatusAllowed {
			continue
		}
		status, err := executeRoute(ctx, deps, a, cfg)
		switch {
		case err != nil || status == store.StatusFailed:
			sum.Failed++
		case status == store.StatusDeferred:
			sum.Skipped++
		default:
			sum.Executed++
		}
	}
	return sum, nil
}

func executeRoute(ctx context.Context, deps Deps, a store.Action, cfg Config) (string, error) {
	now := deps.Now().UTC()
	claimed, err := deps.Days.ClaimRouteDay(ctx, a.ProgramID, a.Subject, a.ActionID, now)
	if err != nil {
		return "", err
	}
	next := a
	next.ExecutedAt = now
	switch {
	case !claimed:
		next.Status, next.Reason = store.StatusDeferred, ReasonRoutedToday
	default:
		next.Status, next.Reason = settleDelivery(DeliverGap(ctx, cfg, BuildGap(a), deps.Senders))
	}
	if _, err := deps.Actions.MoveAction(ctx, &next, store.StatusAllowed); err != nil {
		return "", fmt.Errorf("move route %s: %w", a.ActionID, err)
	}
	detail := executed{
		RunID: a.RunID, ActionID: a.ActionID, ProgramID: a.ProgramID, Kind: Kind, Status: next.Status,
		Delivered: next.Status == store.StatusExecuted, Reason: next.Reason,
	}
	return next.Status, deps.Events.Publish(ctx, EventActionExecuted, detail)
}

func settleDelivery(err error) (status, reason string) {
	switch {
	case err == nil:
		return store.StatusExecuted, ""
	case errors.Is(err, ErrToolNotAllowed):
		return store.StatusFailed, ErrToolNotAllowed.Error()
	}
	return store.StatusFailed, ReasonFailed
}
