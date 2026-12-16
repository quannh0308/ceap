package hold

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	Kind                = "hold"
	StatusHeld          = "held"
	StatusReleased      = "released"
	StatusKept          = "kept"
	AnswerConfirm       = "confirm"
	AnswerDeny          = "deny"
	ResultTimeout       = "timeout"
	TimeoutRelease      = "release"
	ReleaseRetries      = 3
	EventActionExecuted = "ActionExecuted"
	firstBackoff        = time.Second
)

var (
	ErrNoResult    = errors.New("no_result")
	ErrNotHeld     = errors.New("the action is not held")
	ErrNotReleased = errors.New("the result does not release the hold")
)

type ActionStore interface {
	GetAction(ctx context.Context, runID, actionID string) (store.Action, error)
	ListRunActions(ctx context.Context, runID string) ([]store.Action, error)
	MoveAction(ctx context.Context, a *store.Action, from string) (bool, error)
}

type ResultReader interface {
	GetResult(ctx context.Context, runID, actionID string) (store.Result, bool, error)
}

type Webhook interface {
	PostWebhook(ctx context.Context, url string, secret, body []byte) (int, error)
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type Target struct {
	URL    string
	Secret []byte
}

type Deps struct {
	Actions   ActionStore
	Results   ResultReader
	Webhook   Webhook
	Events    Publisher
	Target    func(ctx context.Context, programID string) (Target, error)
	Sleep     func(ctx context.Context, d time.Duration) error
	Now       func() time.Time
	OnTimeout func(ctx context.Context, programID string) (string, error)
	Timer     Timer
}

type executed struct {
	RunID          string `json:"runId"`
	ActionID       string `json:"actionId"`
	ProgramID      string `json:"programId"`
	Kind           string `json:"kind"`
	Status         string `json:"status"`
	DeliveryFailed bool   `json:"deliveryFailed,omitempty"`
}

type release struct {
	RunID     string `json:"runId"`
	ActionID  string `json:"actionId"`
	ProgramID string `json:"programId"`
	Subject   string `json:"subject"`
	Decision  string `json:"decision"`
}

func ExecuteHold(ctx context.Context, deps Deps, a store.Action) (store.Action, error) {
	if a.Kind != Kind || a.Status != store.StatusAllowed {
		return a, fmt.Errorf("hold action %s in status %s: %w", a.ActionID, a.Status, ErrNotHeld)
	}
	held := a
	held.Status, held.ExecutedAt, held.Attempts = StatusHeld, deps.Now().UTC(), a.Attempts+1
	moved, err := deps.Actions.MoveAction(ctx, &held, store.StatusAllowed)
	if err != nil || !moved {
		return a, errors.Join(err, fmtNotMoved(a.ActionID, moved))
	}
	if deps.Timer != nil {
		if err := deps.Timer.ScheduleTimeout(ctx, held); err != nil {
			return held, err
		}
	}
	return held, publishExecuted(ctx, deps, held, false)
}

func ReleaseHold(ctx context.Context, deps Deps, runID, actionID string) (store.Action, error) {
	a, err := deps.Actions.GetAction(ctx, runID, actionID)
	if err != nil {
		return store.Action{}, fmt.Errorf("release hold %s: %w", actionID, err)
	}
	r, found, err := deps.Results.GetResult(ctx, runID, actionID)
	if err != nil {
		return a, fmt.Errorf("release hold %s: %w", actionID, err)
	}
	if !found {
		return a, fmt.Errorf("release hold %s: %w", actionID, ErrNoResult)
	}
	if r.Answer == AnswerDeny {
		return a, fmt.Errorf("release hold %s: %w", actionID, ErrNotReleased)
	}
	return moveHold(ctx, deps, a, StatusReleased)
}

func (d Deps) SettleHold(ctx context.Context, r store.Result) error {
	release := r.Answer == AnswerConfirm
	if r.Kind == ResultTimeout && d.OnTimeout != nil {
		a, err := d.Actions.GetAction(ctx, r.RunID, r.ActionID)
		if err != nil {
			return fmt.Errorf("settle hold %s: %w", r.ActionID, err)
		}
		policy, err := d.OnTimeout(ctx, a.ProgramID)
		if err != nil {
			return fmt.Errorf("settle hold %s: %w", r.ActionID, err)
		}
		release = policy == TimeoutRelease
	}
	var err error
	if release {
		_, err = ReleaseHold(ctx, d, r.RunID, r.ActionID)
	} else {
		_, err = KeepHold(ctx, d, r.RunID, r.ActionID)
	}
	return err
}

func KeepHold(ctx context.Context, deps Deps, runID, actionID string) (store.Action, error) {
	a, err := deps.Actions.GetAction(ctx, runID, actionID)
	if err != nil {
		return store.Action{}, fmt.Errorf("keep hold %s: %w", actionID, err)
	}
	return moveHold(ctx, deps, a, StatusKept)
}

func moveHold(ctx context.Context, deps Deps, a store.Action, to string) (store.Action, error) {
	if a.Status != StatusHeld {
		return a, fmt.Errorf("move hold %s in status %s: %w", a.ActionID, a.Status, ErrNotHeld)
	}
	next := a
	next.Status = to
	moved, err := deps.Actions.MoveAction(ctx, &next, StatusHeld)
	if err != nil || !moved {
		return a, errors.Join(err, fmtNotMoved(a.ActionID, moved))
	}
	failed := false
	if to == StatusReleased {
		failed = postRelease(ctx, deps, next) != nil
	}
	return next, publishExecuted(ctx, deps, next, failed)
}

func fmtNotMoved(actionID string, moved bool) error {
	if moved {
		return nil
	}
	return fmt.Errorf("hold %s changed status meanwhile: %w", actionID, ErrNotHeld)
}

func publishExecuted(ctx context.Context, deps Deps, a store.Action, failed bool) error {
	detail := executed{RunID: a.RunID, ActionID: a.ActionID, ProgramID: a.ProgramID, Kind: Kind, Status: a.Status, DeliveryFailed: failed}
	if err := deps.Events.Publish(ctx, EventActionExecuted, detail); err != nil {
		return fmt.Errorf("publish hold %s: %w", a.ActionID, err)
	}
	return nil
}

func postRelease(ctx context.Context, deps Deps, a store.Action) error {
	target, err := deps.Target(ctx, a.ProgramID)
	if err != nil {
		return fmt.Errorf("read release target of %s: %w", a.ProgramID, err)
	}
	body, err := json.Marshal(release{RunID: a.RunID, ActionID: a.ActionID, ProgramID: a.ProgramID, Subject: a.Subject, Decision: "release"})
	if err != nil {
		return fmt.Errorf("encode release of %s: %w", a.ActionID, err)
	}
	backoff := firstBackoff
	for attempt := 1; ; attempt++ {
		status, err := deps.Webhook.PostWebhook(ctx, target.URL, target.Secret, body)
		if err == nil && status < http.StatusMultipleChoices {
			return nil
		}
		if attempt > ReleaseRetries {
			return fmt.Errorf("post release of %s: status %d: %w", a.ActionID, status, err)
		}
		if err := deps.Sleep(ctx, backoff); err != nil {
			return err
		}
		backoff *= 2
	}
}

func VerifySignature(secret []byte, ts string, body []byte, sig string) bool {
	n, err := strconv.ParseInt(ts, 10, 64)
	return err == nil && hmac.Equal([]byte(signPayload(secret, n, body)), []byte(sig))
}

func signPayload(secret []byte, ts int64, body []byte) string {
	mac := hmac.New(sha256.New, secret)
	mac.Write([]byte(strconv.FormatInt(ts, 10)))
	mac.Write([]byte("."))
	mac.Write(body)
	return "sha256=" + hex.EncodeToString(mac.Sum(nil))
}
