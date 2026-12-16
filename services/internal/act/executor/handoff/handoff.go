package handoff

import (
	"bytes"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	Kind                = "hand_off"
	FormatJSONL         = "jsonl"
	FormatCSV           = "csv"
	ToS3                = "s3"
	ToWebhook           = "webhook"
	EventActionExecuted = "ActionExecuted"
	ReasonWebhookFailed = "webhook_failed"
	Retries             = 3
	armHoldout          = "holdout"
)

var (
	ErrWebhookFailed = errors.New("hand-off webhook failed")
	Backoffs         = []time.Duration{time.Second, 4 * time.Second, 16 * time.Second}
	csvHeader        = []string{"runId", "actionId", "subject", "reason", "suggested", "tier", "expiresAt", "receiptToken"}
)

type Row struct {
	RunID        string `json:"runId"`
	ActionID     string `json:"actionId"`
	Subject      string `json:"subject"`
	Reason       string `json:"reason"`
	Suggested    string `json:"suggested"`
	Tier         string `json:"tier,omitempty"`
	ExpiresAt    string `json:"expiresAt"`
	ReceiptToken string `json:"receiptToken"`
}

type Config struct {
	To, Format, Suggested, URL string
	Secret                     []byte
	ReceiptDays                int
}

type ActionStore interface {
	ListRunActions(ctx context.Context, runID string) ([]store.Action, error)
	MoveAction(ctx context.Context, a *store.Action, from string) (bool, error)
}

type FileStore interface {
	PutNew(ctx context.Context, key, contentType string, body []byte) (bool, error)
}

type Webhook interface {
	PostWebhook(ctx context.Context, url string, secret, body []byte) (int, error)
}

type RecordSink interface {
	PutActionRecords(ctx context.Context, records []chooser.ActionRecord) error
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type Deps struct {
	Actions ActionStore
	Files   FileStore
	Webhook Webhook
	Events  Publisher
	Records RecordSink
	Sign    func(runID, actionID string, expires time.Time) string
	Sleep   func(ctx context.Context, d time.Duration) error
	Now     func() time.Time
}

type Summary struct {
	RunID    string `json:"runId"`
	Kind     string `json:"kind"`
	Key      string `json:"key,omitempty"`
	Executed int    `json:"executed"`
	Failed   int    `json:"failed"`
	Existed  bool   `json:"existed,omitempty"`
}

func FileKey(programID, runID, format string) string {
	return fmt.Sprintf("handoff/%s/%s.%s", programID, runID, format)
}

func ReceiptsKey(programID, runID string) string {
	return fmt.Sprintf("handoff/%s/%s.receipts.jsonl", programID, runID)
}

func SelectActions(actions []store.Action) []store.Action {
	var out []store.Action
	for i := range actions {
		if a := actions[i]; a.Kind == Kind && a.Status == store.StatusAllowed && a.Arm != armHoldout {
			out = append(out, a)
		}
	}
	return out
}

func BuildRow(a store.Action, suggested string, expires time.Time, token string) Row {
	var d struct {
		Reason string `json:"reason"`
		Tier   string `json:"tier"`
	}
	if err := json.Unmarshal([]byte(a.Value), &d); err != nil {
		d.Reason = a.Value
	}
	return Row{
		RunID: a.RunID, ActionID: a.ActionID, Subject: a.Subject, Reason: d.Reason, Suggested: suggested,
		Tier: d.Tier, ExpiresAt: expires.UTC().Format(time.RFC3339), ReceiptToken: token,
	}
}

func EncodeRows(rows []Row, format string) (body []byte, contentType string, err error) {
	var buf bytes.Buffer
	if format == FormatCSV {
		w := csv.NewWriter(&buf)
		records := [][]string{csvHeader}
		for i := range rows {
			r := &rows[i]
			records = append(records, []string{r.RunID, r.ActionID, r.Subject, r.Reason, r.Suggested, r.Tier, r.ExpiresAt, r.ReceiptToken})
		}
		if err := w.WriteAll(records); err != nil {
			return nil, "", fmt.Errorf("encode hand-off csv: %w", err)
		}
		return buf.Bytes(), "text/csv", nil
	}
	enc := json.NewEncoder(&buf)
	for i := range rows {
		if err := enc.Encode(rows[i]); err != nil {
			return nil, "", fmt.Errorf("encode hand-off row %s: %w", rows[i].ActionID, err)
		}
	}
	return buf.Bytes(), "application/x-ndjson", nil
}

func ExecuteHandOff(ctx context.Context, deps Deps, run store.Run, cfg Config) (Summary, error) {
	all, err := deps.Actions.ListRunActions(ctx, run.RunID)
	if err != nil {
		return Summary{}, fmt.Errorf("list hand-offs of run %s: %w", run.RunID, err)
	}
	actions := SelectActions(all)
	sum := Summary{RunID: run.RunID, Kind: Kind}
	if len(actions) == 0 {
		return sum, nil
	}
	now := deps.Now().UTC()
	expires := now.AddDate(0, 0, cfg.ReceiptDays)
	rows := make([]Row, len(actions))
	for i := range actions {
		a := &actions[i]
		rows[i] = BuildRow(*a, cfg.Suggested, expires, deps.Sign(a.RunID, a.ActionID, expires))
	}
	body, contentType, err := EncodeRows(rows, cfg.Format)
	if err != nil {
		return Summary{}, err
	}
	sum.Key = FileKey(run.ProgramID, run.RunID, cfg.Format)
	created, err := deps.Files.PutNew(ctx, sum.Key, contentType, body)
	if err != nil {
		return Summary{}, fmt.Errorf("write hand-off %s: %w", sum.Key, err)
	}
	sum.Existed = !created
	status, reason := store.StatusExecuted, ""
	if created && cfg.To == ToWebhook {
		if err := postBatch(ctx, deps, cfg, body); err != nil {
			status, reason = store.StatusFailed, ReasonWebhookFailed
		}
	}
	return settleActions(ctx, deps, actions, status, reason, now, sum)
}

func postBatch(ctx context.Context, deps Deps, cfg Config, body []byte) error {
	for attempt := 0; ; attempt++ {
		code, err := deps.Webhook.PostWebhook(ctx, cfg.URL, cfg.Secret, body)
		if err == nil && code < http.StatusMultipleChoices {
			return nil
		}
		if attempt >= Retries {
			return fmt.Errorf("after %d retries: %w", Retries, ErrWebhookFailed)
		}
		if err := deps.Sleep(ctx, Backoffs[attempt]); err != nil {
			return err
		}
	}
}

func buildRecord(a *store.Action) chooser.ActionRecord {
	id, at, arm := a.ActionID, chooser.FormatTimestamp(a.ExecutedAt), string(chooser.ArmTreated)
	rec := chooser.ActionRecord{
		RunID: a.RunID, Program: a.ProgramID, GapID: a.GapID, Subject: a.Subject, Kind: Kind, Status: a.Status,
		ActionID: &id, ChosenAt: at, ExecutedAt: &at, PSuccess: &a.PSuccess, Cost: &a.Cost, EV: &a.EV, Arm: &arm,
	}
	if a.Reason != "" {
		reason := a.Reason
		rec.Note = &reason
	}
	return rec
}

func settleActions(ctx context.Context, deps Deps, actions []store.Action, status, reason string, now time.Time, sum Summary) (Summary, error) {
	var records []chooser.ActionRecord
	for i := range actions {
		next := actions[i]
		next.Status, next.Reason, next.ExecutedAt = status, reason, now
		moved, err := deps.Actions.MoveAction(ctx, &next, store.StatusAllowed)
		if err != nil {
			return Summary{}, fmt.Errorf("move hand-off %s: %w", next.ActionID, err)
		}
		if !moved {
			continue
		}
		records = append(records, buildRecord(&next))
		if status == store.StatusExecuted {
			sum.Executed++
		} else {
			sum.Failed++
		}
		detail := map[string]any{"runId": next.RunID, "actionId": next.ActionID, "programId": next.ProgramID, "kind": Kind, "status": status, "key": sum.Key}
		if err := deps.Events.Publish(ctx, EventActionExecuted, detail); err != nil {
			return Summary{}, fmt.Errorf("emit hand-off %s: %w", next.ActionID, err)
		}
	}
	if len(records) == 0 {
		return sum, nil
	}
	if err := deps.Records.PutActionRecords(ctx, records); err != nil {
		return Summary{}, fmt.Errorf("record hand-offs: %w", err)
	}
	return sum, nil
}
