package handoff

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeActions struct {
	actions []store.Action
	moved   map[string]string
}

func (f *fakeActions) ListRunActions(_ context.Context, _ string) ([]store.Action, error) {
	return f.actions, nil
}

func (f *fakeActions) MoveAction(_ context.Context, a *store.Action, _ string) (bool, error) {
	if f.moved == nil {
		f.moved = map[string]string{}
	}
	if _, done := f.moved[a.ActionID]; done {
		return false, nil
	}
	f.moved[a.ActionID] = a.Status
	return true, nil
}

type fakeFiles struct {
	files map[string][]byte
	puts  int
}

func (f *fakeFiles) PutNew(_ context.Context, key, _ string, body []byte) (bool, error) {
	f.puts++
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	if _, ok := f.files[key]; ok {
		return false, nil
	}
	f.files[key] = body
	return true, nil
}

type fakeHook struct {
	codes []int
	calls int
}

func (f *fakeHook) PostWebhook(_ context.Context, _ string, _, _ []byte) (int, error) {
	f.calls++
	if len(f.codes) == 0 {
		return 200, nil
	}
	c := f.codes[0]
	f.codes = f.codes[1:]
	return c, nil
}

type memRecords struct{ records []chooser.ActionRecord }

func (m *memRecords) PutActionRecords(_ context.Context, r []chooser.ActionRecord) error {
	m.records = append(m.records, r...)
	return nil
}

type nopEvents struct{}

func (nopEvents) Publish(context.Context, string, any) error { return nil }

var now = time.Date(2026, 12, 14, 6, 0, 0, 0, time.UTC)

func buildDeps(a *fakeActions, f *fakeFiles, h *fakeHook) Deps {
	return Deps{
		Actions: a, Files: f, Webhook: h, Events: nopEvents{}, Records: &memRecords{},
		Sign:  func(_, actionID string, _ time.Time) string { return "tok-" + actionID },
		Sleep: func(context.Context, time.Duration) error { return nil }, Now: func() time.Time { return now },
	}
}

func buildAction(id, arm, status string) store.Action {
	return store.Action{RunID: "r1", ActionID: id, ProgramID: "win-back", Subject: "C" + id, Kind: Kind, Status: status, Arm: arm,
		Value: `{"reason":"spend fell 60% against the previous 90 days","tier":"at_risk"}`}
}

func TestExecuteHandOffWritesOneFileOfTreatedRows(t *testing.T) {
	acts := &fakeActions{actions: []store.Action{
		buildAction("a1", "treated", store.StatusAllowed), buildAction("a2", "holdout", store.StatusAllowed),
		buildAction("a3", "treated", store.StatusDeferred), {ActionID: "a4", Kind: "ask", Status: store.StatusAllowed},
	}}
	files := &fakeFiles{}
	run := store.Run{RunID: "r1", ProgramID: "win-back"}
	cfg := Config{To: ToS3, Format: FormatJSONL, Suggested: "win_back_offer", ReceiptDays: 3}
	deps := buildDeps(acts, files, &fakeHook{})
	sum, err := ExecuteHandOff(context.Background(), deps, run, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if sum.Executed != 1 || sum.Key != "handoff/win-back/r1.jsonl" {
		t.Fatalf("summary = %+v", sum)
	}
	recs := deps.Records.(*memRecords).records
	if len(recs) != 1 || *recs[0].Arm != "treated" || recs[0].Status != store.StatusExecuted || recs[0].Kind != Kind {
		t.Fatalf("records = %+v", recs)
	}
	var row Row
	if err := json.Unmarshal(files.files[sum.Key], &row); err != nil {
		t.Fatal(err)
	}
	want := Row{RunID: "r1", ActionID: "a1", Subject: "Ca1", Reason: "spend fell 60% against the previous 90 days", Suggested: "win_back_offer",
		Tier: "at_risk", ExpiresAt: "2026-12-17T06:00:00Z", ReceiptToken: "tok-a1"}
	if row != want {
		t.Fatalf("row = %+v, want %+v", row, want)
	}
}

func TestExecuteHandOffIsIdempotentOnRunID(t *testing.T) {
	acts := &fakeActions{actions: []store.Action{buildAction("a1", "treated", store.StatusAllowed)}}
	files, hook := &fakeFiles{}, &fakeHook{}
	deps := buildDeps(acts, files, hook)
	cfg := Config{To: ToWebhook, Format: FormatCSV, Suggested: "loyalty_offer", ReceiptDays: 3}
	run := store.Run{RunID: "r1", ProgramID: "win-back"}
	for range 3 {
		if _, err := ExecuteHandOff(context.Background(), deps, run, cfg); err != nil {
			t.Fatal(err)
		}
	}
	if len(files.files) != 1 || hook.calls != 1 {
		t.Fatalf("files %d, webhook calls %d; want 1 and 1", len(files.files), hook.calls)
	}
	if !strings.HasPrefix(string(files.files["handoff/win-back/r1.csv"]), "runId,actionId,subject") {
		t.Fatalf("csv = %q", files.files["handoff/win-back/r1.csv"])
	}
}

func TestExecuteHandOffMarksFailedAfterWebhookRetries(t *testing.T) {
	acts := &fakeActions{actions: []store.Action{buildAction("a1", "treated", store.StatusAllowed)}}
	hook := &fakeHook{codes: []int{500, 500, 500, 500}}
	sum, err := ExecuteHandOff(context.Background(), buildDeps(acts, &fakeFiles{}, hook), store.Run{RunID: "r1", ProgramID: "p"},
		Config{To: ToWebhook, Format: FormatJSONL, Suggested: "x", ReceiptDays: 3})
	if err != nil || sum.Failed != 1 || hook.calls != Retries+1 || acts.moved["a1"] != store.StatusFailed {
		t.Fatalf("sum %+v err %v calls %d moved %v", sum, err, hook.calls, acts.moved)
	}
	if !errors.Is(postBatch(context.Background(), buildDeps(acts, &fakeFiles{}, &fakeHook{codes: []int{500, 500, 500, 500}}), Config{}, nil), ErrWebhookFailed) {
		t.Fatal("postBatch must wrap ErrWebhookFailed")
	}
}

func TestBuildRowTakesPlainReason(t *testing.T) {
	r := BuildRow(store.Action{ActionID: "a", Value: "no spend in 60 days"}, "wake_up", now, "t")
	if r.Reason != "no spend in 60 days" || r.Tier != "" {
		t.Fatalf("row = %+v", r)
	}
}

func TestControlGroupIsNeverHandedOff(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 50).Draw(t, "n")
		var actions []store.Action
		for i := range n {
			arm := rapid.SampledFrom([]string{"treated", "holdout"}).Draw(t, "arm")
			status := rapid.SampledFrom([]string{store.StatusAllowed, store.StatusDeferred, "held_out"}).Draw(t, "status")
			actions = append(actions, buildAction(string(rune('a'+i%26))+string(rune('0'+i/26)), arm, status))
		}
		for _, a := range SelectActions(actions) {
			if a.Arm == "holdout" || a.Status != store.StatusAllowed {
				t.Fatalf("selected %+v", a)
			}
		}
	})
}

func TestHandOffIsWrittenAtMostOnce(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		retries := rapid.IntRange(1, 6).Draw(t, "retries")
		acts := &fakeActions{actions: []store.Action{buildAction("a1", "treated", store.StatusAllowed), buildAction("a2", "treated", store.StatusAllowed)}}
		files := &fakeFiles{}
		executed := 0
		for range retries {
			sum, err := ExecuteHandOff(context.Background(), buildDeps(acts, files, &fakeHook{}), store.Run{RunID: "r1", ProgramID: "p"},
				Config{To: ToS3, Format: FormatJSONL, Suggested: "x", ReceiptDays: 3})
			if err != nil {
				t.Fatal(err)
			}
			executed += sum.Executed
		}
		if len(files.files) != 1 || executed != 2 {
			t.Fatalf("files %d executed %d", len(files.files), executed)
		}
	})
}
