package appcall

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	EventActionExecuted = "ActionExecuted"
	ReasonNotInstalled  = "app_not_installed"
	ReasonAppFailed     = "app_failed"
	ReasonBadReply      = "app_reply_invalid"
	ReasonNoAnswer      = "app_no_answer"
	askKind             = "ask"
)

type ActionStore interface {
	ListRunActions(ctx context.Context, runID string) ([]store.Action, error)
	MoveAction(ctx context.Context, a *store.Action, from string) (bool, error)
}

type InstallReader interface {
	ListInstalls(ctx context.Context) ([]store.Install, error)
}

type SecretReader interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type Deps struct {
	Actions  ActionStore
	Installs InstallReader
	Secrets  SecretReader
	Invoker  app.Invoker
	Events   Publisher
	Buckets  BucketStore
	Stage    string
	Links    func(a store.Action) (answerURL, optOutURL string, err error)
	Sleep    func(ctx context.Context, d time.Duration) error
	Now      func() time.Time
}

type Call struct {
	Kind   string
	Ref    string
	Config map[string]string
	Limit  *app.RateLimit
}

type Summary struct {
	RunID    string `json:"runId"`
	Kind     string `json:"kind"`
	App      string `json:"app"`
	Executed int    `json:"executed"`
	Failed   int    `json:"failed"`
	Delayed  int    `json:"overRateLimit"`
}

type executed struct {
	RunID     string `json:"runId"`
	ActionID  string `json:"actionId"`
	ProgramID string `json:"programId"`
	Kind      string `json:"kind"`
	Channel   string `json:"channel"`
	Status    string `json:"status"`
	Delivered bool   `json:"delivered"`
	Reason    string `json:"reason,omitempty"`
}

func ExecuteAppActions(ctx context.Context, deps Deps, run store.Run, call Call) (Summary, error) {
	ctx = obs.WithRun(ctx, run.RunID)
	appID, name, ok := app.ParseChannelRef(call.Ref)
	if !ok {
		return Summary{}, fmt.Errorf("run %s channel %q: %w", run.RunID, call.Ref, app.ErrBadReply)
	}
	actions, err := deps.Actions.ListRunActions(ctx, run.RunID)
	if err != nil {
		return Summary{}, fmt.Errorf("list %s actions of run %s: %w", call.Kind, run.RunID, err)
	}
	sum := Summary{RunID: run.RunID, Kind: call.Kind, App: appID + "/" + name}
	d, reason, err := buildDispatcher(ctx, deps, appID)
	if err != nil {
		return Summary{}, err
	}
	for i := range actions {
		a := actions[i]
		if a.Kind != call.Kind || a.Status != store.StatusAllowed {
			continue
		}
		status, delayed, err := executeAction(ctx, deps, d, reason, a, call)
		if err != nil {
			return sum, err
		}
		countStatus(&sum, status)
		if delayed {
			sum.Delayed++
		}
	}
	return sum, nil
}

func countStatus(sum *Summary, status string) {
	switch status {
	case store.StatusExecuted:
		sum.Executed++
	case store.StatusFailed:
		sum.Failed++
	}
}

func buildDispatcher(ctx context.Context, deps Deps, appID string) (app.Dispatcher, string, error) {
	installs, err := deps.Installs.ListInstalls(ctx)
	if err != nil {
		return app.Dispatcher{}, "", fmt.Errorf("read installs: %w", err)
	}
	for i := range installs {
		in := &installs[i]
		if in.AppID != appID || in.Disabled {
			continue
		}
		key, err := deps.Secrets.GetSecret(ctx, app.SigningKeyName(deps.Stage, appID))
		if err != nil {
			return app.Dispatcher{}, "", fmt.Errorf("read signing key of app %s: %w", appID, err)
		}
		return app.Dispatcher{Invoker: deps.Invoker, Target: resolveTarget(deps.Stage, in), Key: key, Sleep: deps.Sleep}, "", nil
	}
	return app.Dispatcher{}, ReasonNotInstalled, nil
}

func resolveTarget(stage string, in *store.Install) app.Target {
	if in.Runtime == app.RuntimeExternal {
		return app.Target{Runtime: app.TargetHTTPS, Name: in.Target}
	}
	return app.Target{Runtime: app.TargetLambda, Name: app.StackName(stage, in.AppID)}
}

func executeAction(ctx context.Context, deps Deps, d app.Dispatcher, reason string, a store.Action, call Call) (status string, delayed bool, err error) {
	ctx = obs.WithAction(ctx, a.ActionID)
	next := a
	next.Status, next.Reason = store.StatusFailed, reason
	if reason == "" {
		appID, name, _ := app.ParseChannelRef(call.Ref)
		next.RateLimited, err = waitForToken(ctx, deps, BucketID(appID, name), call.Limit)
		if err != nil {
			return "", next.RateLimited, err
		}
		next.Status, next.Reason = dispatchOne(ctx, deps, d, a, call)
	}
	next.ExecutedAt = deps.Now().UTC()
	next.Attempts = a.Attempts + 1
	moved, err := deps.Actions.MoveAction(ctx, &next, store.StatusAllowed)
	if err != nil {
		return "", next.RateLimited, fmt.Errorf("move action %s: %w", a.ActionID, err)
	}
	if !moved {
		return "", next.RateLimited, nil
	}
	detail := executed{
		RunID: a.RunID, ActionID: a.ActionID, ProgramID: a.ProgramID, Kind: a.Kind, Channel: call.Ref,
		Status: next.Status, Delivered: next.Status == store.StatusExecuted, Reason: next.Reason,
	}
	return next.Status, next.RateLimited, deps.Events.Publish(ctx, EventActionExecuted, detail)
}

func dispatchOne(ctx context.Context, deps Deps, d app.Dispatcher, a store.Action, call Call) (status, reason string) {
	req := buildRequest(a, call)
	if deps.Links != nil && a.Kind == askKind {
		answer, optOut, err := deps.Links(a)
		if err != nil {
			return store.StatusFailed, ReasonAppFailed
		}
		req.Gap["answerUrl"], req.Gap["optOutUrl"] = answer, optOut
	}
	status, reason = settleReply(app.DispatchAction(ctx, d, req))
	slog.InfoContext(ctx, "app call", "ref", call.Ref, "status", status, "reason", reason)
	return status, reason
}

func buildRequest(a store.Action, call Call) app.ChannelRequest {
	gap := map[string]any{
		"programId": a.ProgramID, "runId": a.RunID, "gapId": a.GapID, "subject": a.Subject, "field": a.Field, "value": a.Value,
	}
	cfg := call.Config
	if cfg == nil {
		cfg = map[string]string{}
	}
	return app.ChannelRequest{ActionID: a.ActionID, IdempotencyKey: app.IdempotencyKey(a.ActionID, 1), Kind: a.Kind, Gap: gap, Config: cfg}
}

func settleReply(reply app.ChannelReply, err error) (status, reason string) {
	switch {
	case errors.Is(err, app.ErrGaveUp):
		return store.StatusFailed, ReasonNoAnswer
	case errors.Is(err, app.ErrBadReply):
		return store.StatusFailed, ReasonBadReply
	case err != nil:
		return store.StatusFailed, ReasonAppFailed
	case reply.Status == app.StatusFailed:
		return store.StatusFailed, ReasonAppFailed
	}
	return store.StatusExecuted, ""
}
