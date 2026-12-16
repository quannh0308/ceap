package result

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	KindAnswer          = "answer"
	KindOptOut          = "opt_out"
	KindTimeout         = "timeout"
	KindReceipt         = "receipt"
	kindHandOff         = "hand_off"
	SourceExecutor      = "executor"
	kindHold            = "hold"
	ScopeAll            = "all"
	SourcePerson        = "person"
	MaxAnswerLength     = 1000
	EventResultCaptured = "ResultCaptured"
)

var ErrBadResult = errors.New("invalid_result")

const (
	HoldConfirm = "confirm"
	HoldDeny    = "deny"
)

type ActionReader interface {
	GetAction(ctx context.Context, runID, actionID string) (store.Action, error)
}

type Store interface {
	PutResult(ctx context.Context, r store.Result) error
}

type OptOutStore interface {
	PutOptOut(ctx context.Context, personKey, programID, actionID string, at time.Time) error
}

type RowSink interface {
	SendRecords(ctx context.Context, items []any) error
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type HoldSettler interface {
	SettleHold(ctx context.Context, r store.Result) error
}

type Deps struct {
	Holds   HoldSettler
	Key     []byte
	Actions ActionReader
	Results Store
	OptOuts OptOutStore
	Rows    RowSink
	Events  Publisher
	Now     func() time.Time
}

type Input struct {
	Token, Kind, Answer, Scope string
}

type Captured struct {
	ResultID, ActionID, RunID string
}

type capturedEvent struct {
	RunID    string `json:"runId"`
	ActionID string `json:"actionId"`
	ResultID string `json:"resultId"`
	Kind     string `json:"kind"`
	Answer   string `json:"answer,omitempty"`
	JobState string `json:"jobState,omitempty"`
}

func CaptureResult(ctx context.Context, deps Deps, in Input) (Captured, error) {
	now := deps.Now()
	claims, err := VerifyToken(deps.Key, in.Token, now)
	if err != nil {
		return Captured{}, err
	}
	a, err := deps.Actions.GetAction(ctx, claims.RunID, claims.ActionID)
	if errors.Is(err, store.ErrActionNotFound) {
		return Captured{}, fmt.Errorf("token for action %s: %w", claims.ActionID, ErrInvalidToken)
	}
	if err != nil {
		return Captured{}, err
	}
	out := Captured{ResultID: a.ActionID, ActionID: a.ActionID, RunID: a.RunID}
	switch in.Kind {
	case KindAnswer:
		return out, captureAnswer(ctx, deps, &a, in.Answer, now)
	case KindOptOut:
		return out, captureOptOut(ctx, deps, &a, in.Scope, now)
	case KindReceipt:
		return out, captureReceipt(ctx, deps, &a, in.Answer, now)
	}
	return Captured{}, fmt.Errorf("kind %q: %w", in.Kind, ErrBadResult)
}

func captureAnswer(ctx context.Context, deps Deps, a *store.Action, answer string, now time.Time) error {
	answer = strings.TrimSpace(answer)
	if answer == "" || utf8.RuneCountInString(answer) > MaxAnswerLength {
		return fmt.Errorf("the answer must have 1 to %d characters: %w", MaxAnswerLength, ErrBadResult)
	}
	if a.Kind == kindHold && answer != HoldConfirm && answer != HoldDeny {
		return fmt.Errorf("a hold answer must be %s or %s: %w", HoldConfirm, HoldDeny, ErrBadResult)
	}
	return storeResult(ctx, deps, a, KindAnswer, answer, SourcePerson, now)
}

var ReceiptStatuses = []string{"sent", "skipped", "failed"}

func captureReceipt(ctx context.Context, deps Deps, a *store.Action, status string, now time.Time) error {
	if a.Kind != kindHandOff {
		return fmt.Errorf("a receipt is for a hand_off action, not %s: %w", a.Kind, ErrBadResult)
	}
	if !slices.Contains(ReceiptStatuses, strings.TrimSpace(status)) {
		return fmt.Errorf("a receipt status must be sent, skipped or failed: %w", ErrBadResult)
	}
	return storeResult(ctx, deps, a, KindReceipt, strings.TrimSpace(status), SourceExecutor, now)
}

func CaptureTimeout(ctx context.Context, deps Deps, runID, actionID string) error {
	a, err := deps.Actions.GetAction(ctx, runID, actionID)
	if err != nil {
		return err
	}
	if a.Kind != kindHold {
		return fmt.Errorf("timeout for %s action %s: %w", a.Kind, actionID, ErrBadResult)
	}
	return storeResult(ctx, deps, &a, KindTimeout, KindTimeout, SourceExecutor, deps.Now())
}

func storeResult(ctx context.Context, deps Deps, a *store.Action, kind, answer, source string, now time.Time) error {
	r := store.Result{
		RunID: a.RunID, ActionID: a.ActionID, ResultID: a.ActionID, Kind: kind, Answer: answer, Source: source,
		CapturedAt: now.UTC().Truncate(time.Second),
	}
	if err := deps.Results.PutResult(ctx, r); err != nil {
		return err
	}
	if a.Kind == kindHold && deps.Holds != nil {
		if err := deps.Holds.SettleHold(ctx, r); err != nil {
			return fmt.Errorf("settle hold %s: %w", a.ActionID, err)
		}
	}
	row := Row{
		ResultID: a.ActionID, RunID: a.RunID, ActionID: a.ActionID, Program: a.ProgramID, GapID: a.GapID, Subject: a.Subject,
		Field: a.Field, Kind: a.Kind, Value: answer, Source: source, CapturedAt: FormatTime(now),
	}
	if err := deps.Rows.SendRecords(ctx, []any{row}); err != nil {
		return fmt.Errorf("write result of action %s: %w", a.ActionID, err)
	}
	event := capturedEvent{RunID: a.RunID, ActionID: a.ActionID, ResultID: a.ActionID, Kind: a.Kind}
	if a.Kind == kindHold {
		event.Answer = answer
	}
	if kind == KindJobState {
		event.JobState = answer
	}
	if err := deps.Events.Publish(ctx, EventResultCaptured, event); err != nil {
		return fmt.Errorf("emit %s for action %s: %w", EventResultCaptured, a.ActionID, err)
	}
	return nil
}

func captureOptOut(ctx context.Context, deps Deps, a *store.Action, scope string, now time.Time) error {
	if a.PersonKey == "" {
		return fmt.Errorf("action %s names no person: %w", a.ActionID, ErrBadResult)
	}
	programID := a.ProgramID
	if scope == ScopeAll {
		programID = ""
	}
	return deps.OptOuts.PutOptOut(ctx, a.PersonKey, programID, a.ActionID, now)
}
