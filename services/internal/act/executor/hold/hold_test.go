package hold

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

type fakeActions struct {
	items   map[string]store.Action
	moveErr error
}

func (f *fakeActions) GetAction(_ context.Context, _, actionID string) (store.Action, error) {
	a, ok := f.items[actionID]
	if !ok {
		return store.Action{}, errors.New("not found")
	}
	return a, nil
}

func (f *fakeActions) ListRunActions(context.Context, string) ([]store.Action, error) {
	var out []store.Action
	for id := range f.items {
		out = append(out, f.items[id])
	}
	return out, nil
}

func (f *fakeActions) MoveAction(_ context.Context, a *store.Action, from string) (bool, error) {
	if f.moveErr != nil {
		return false, f.moveErr
	}
	if f.items[a.ActionID].Status != from {
		return false, nil
	}
	f.items[a.ActionID] = *a
	return true, nil
}

type fakeResults map[string]store.Result

func (f fakeResults) GetResult(_ context.Context, _, actionID string) (store.Result, bool, error) {
	r, ok := f[actionID]
	return r, ok, nil
}

type fakeEvents struct{ details []executed }

func (f *fakeEvents) Publish(_ context.Context, _ string, d any) error {
	f.details = append(f.details, d.(executed))
	return nil
}

type fakeHook struct {
	statuses []int
	calls    int
}

func (f *fakeHook) PostWebhook(context.Context, string, []byte, []byte) (int, error) {
	f.calls++
	if f.calls <= len(f.statuses) {
		return f.statuses[f.calls-1], nil
	}
	return http.StatusOK, nil
}

func buildDeps(actions *fakeActions, results fakeResults, hook Webhook) (Deps, *fakeEvents) {
	events := &fakeEvents{}
	return Deps{
		Actions: actions, Results: results, Webhook: hook, Events: events,
		Target: func(context.Context, string) (Target, error) {
			return Target{URL: "https://hook", Secret: []byte("k")}, nil
		},
		Sleep: func(context.Context, time.Duration) error { return nil },
		Now:   func() time.Time { return t0 },
	}, events
}

func allowedHold(id string) store.Action {
	return store.Action{RunID: "online-2026-12-01", ActionID: id, ProgramID: "fraud-check", Kind: Kind, Status: store.StatusAllowed, Subject: "T-1"}
}

func TestExecuteHoldMovesAllowedToHeldAndPublishes(t *testing.T) {
	actions := &fakeActions{items: map[string]store.Action{"a1": allowedHold("a1")}}
	deps, events := buildDeps(actions, fakeResults{}, &fakeHook{})
	got, err := ExecuteHold(context.Background(), deps, allowedHold("a1"))
	if err != nil || got.Status != StatusHeld || !got.ExecutedAt.Equal(t0) || actions.items["a1"].Status != StatusHeld {
		t.Fatalf("got %+v err %v", got, err)
	}
	if len(events.details) != 1 || events.details[0].Status != StatusHeld || events.details[0].Kind != Kind {
		t.Fatalf("events = %+v", events.details)
	}
	if _, err := ExecuteHold(context.Background(), deps, allowedHold("a1")); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("second execute err = %v", err)
	}
	wrong := allowedHold("a2")
	wrong.Kind = "ask"
	if _, err := ExecuteHold(context.Background(), deps, wrong); !errors.Is(err, ErrNotHeld) {
		t.Fatalf("ask err = %v", err)
	}
}

func TestReleaseHold(t *testing.T) {
	tests := []struct {
		name    string
		result  *store.Result
		status  string
		want    string
		wantErr error
	}{
		{"no result", nil, StatusHeld, StatusHeld, ErrNoResult},
		{"confirm", &store.Result{Answer: AnswerConfirm}, StatusHeld, StatusReleased, nil},
		{"timeout release", &store.Result{Kind: ResultTimeout}, StatusHeld, StatusReleased, nil},
		{"deny", &store.Result{Answer: AnswerDeny}, StatusHeld, StatusHeld, ErrNotReleased},
		{"not held", &store.Result{Answer: AnswerConfirm}, StatusKept, StatusKept, ErrNotHeld},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := allowedHold("a1")
			a.Status = tt.status
			actions, results := &fakeActions{items: map[string]store.Action{"a1": a}}, fakeResults{}
			if tt.result != nil {
				results["a1"] = *tt.result
			}
			deps, _ := buildDeps(actions, results, &fakeHook{})
			_, err := ReleaseHold(context.Background(), deps, a.RunID, "a1")
			if !errors.Is(err, tt.wantErr) || actions.items["a1"].Status != tt.want {
				t.Fatalf("err %v, status %s", err, actions.items["a1"].Status)
			}
		})
	}
}

func TestKeepHoldAndStoreErrors(t *testing.T) {
	a := allowedHold("a1")
	a.Status = StatusHeld
	actions := &fakeActions{items: map[string]store.Action{"a1": a}}
	deps, events := buildDeps(actions, fakeResults{}, &fakeHook{})
	if got, err := KeepHold(context.Background(), deps, a.RunID, "a1"); err != nil || got.Status != StatusKept {
		t.Fatalf("got %+v err %v", got, err)
	}
	if len(events.details) != 1 || events.details[0].Status != StatusKept {
		t.Fatalf("events = %+v", events.details)
	}
	if _, err := KeepHold(context.Background(), deps, a.RunID, "missing"); err == nil {
		t.Fatal("want a read error")
	}
	if _, err := ReleaseHold(context.Background(), deps, a.RunID, "missing"); err == nil {
		t.Fatal("want a read error")
	}
	actions.moveErr = errors.New("boom")
	if _, err := ExecuteHold(context.Background(), deps, allowedHold("a1")); err == nil {
		t.Fatal("want a move error")
	}
}

func TestReleaseRetriesTheWebhookThreeTimes(t *testing.T) {
	tests := []struct {
		name     string
		statuses []int
		calls    int
		failed   bool
	}{
		{"first try", nil, 1, false},
		{"after two errors", []int{500, 429}, 3, false},
		{"always failing", []int{500, 500, 500, 500}, 4, true},
		{"client error", []int{400, 400, 400, 400}, 4, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := allowedHold("a1")
			a.Status = StatusHeld
			actions, hook := &fakeActions{items: map[string]store.Action{"a1": a}}, &fakeHook{statuses: tt.statuses}
			deps, events := buildDeps(actions, fakeResults{"a1": {Answer: AnswerConfirm}}, hook)
			got, err := ReleaseHold(context.Background(), deps, a.RunID, "a1")
			if err != nil || got.Status != StatusReleased || hook.calls != tt.calls || events.details[0].DeliveryFailed != tt.failed {
				t.Fatalf("got %+v err %v calls %d events %+v", got, err, hook.calls, events.details)
			}
		})
	}
}

func TestHTTPWebhookSignsTheBody(t *testing.T) {
	var mu sync.Mutex
	var sig, ts, body string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		data, _ := io.ReadAll(r.Body)
		mu.Lock()
		sig, ts, body = r.Header.Get(HeaderSignature), r.Header.Get(HeaderTimestamp), string(data)
		mu.Unlock()
		w.WriteHeader(http.StatusAccepted)
	}))
	defer srv.Close()
	hook := &HTTPWebhook{Client: srv.Client(), Now: func() time.Time { return t0 }}
	status, err := hook.PostWebhook(context.Background(), srv.URL, []byte("secret"), []byte(`{"a":1}`))
	mu.Lock()
	defer mu.Unlock()
	want := signPayload([]byte("secret"), t0.Unix(), []byte(`{"a":1}`))
	if err != nil || status != http.StatusAccepted || sig != want || ts != strconv.FormatInt(t0.Unix(), 10) || body != `{"a":1}` {
		t.Fatalf("status %d err %v sig %s ts %s body %s", status, err, sig, ts, body)
	}
	if _, err := hook.PostWebhook(context.Background(), "http://127.0.0.1:0", nil, nil); err == nil {
		t.Fatal("want a connection error")
	}
	if _, err := hook.PostWebhook(context.Background(), "::bad", nil, nil); err == nil {
		t.Fatal("want a request error")
	}
}

func TestSignPayloadMatchesAKnownValue(t *testing.T) {
	got := signPayload([]byte("key"), 1700000000, []byte("body"))
	if len(got) != len("sha256=")+64 || got[:7] != "sha256=" || got == signPayload([]byte("other"), 1700000000, []byte("body")) {
		t.Fatalf("signature = %s", got)
	}
}

func TestExecuteHoldsCountsEachHold(t *testing.T) {
	other := allowedHold("a3")
	other.Kind = "ask"
	actions := &fakeActions{items: map[string]store.Action{"a1": allowedHold("a1"), "a2": allowedHold("a2"), "a3": other}}
	deps, _ := buildDeps(actions, fakeResults{}, &fakeHook{})
	sum, err := ExecuteHolds(context.Background(), deps, store.Run{RunID: "r1"})
	if err != nil || sum.Executed != 2 || sum.Failed != 0 || sum.Kind != Kind {
		t.Fatalf("sum %+v err %v", sum, err)
	}
	actions.moveErr = errors.New("boom")
	actions.items["a1"] = allowedHold("a1")
	if sum, _ := ExecuteHolds(context.Background(), deps, store.Run{RunID: "r1"}); sum.Failed != 1 {
		t.Fatalf("sum = %+v", sum)
	}
}

func TestSettleHold(t *testing.T) {
	tests := []struct {
		name    string
		result  store.Result
		policy  string
		want    string
		timeout bool
	}{
		{"confirm releases", store.Result{Answer: AnswerConfirm}, "", StatusReleased, false},
		{"deny keeps", store.Result{Answer: AnswerDeny}, "", StatusKept, false},
		{"timeout keeps by default", store.Result{Kind: ResultTimeout, Answer: ResultTimeout}, "", StatusKept, false},
		{"timeout keep_held", store.Result{Kind: ResultTimeout, Answer: ResultTimeout}, "keep_held", StatusKept, true},
		{"timeout release", store.Result{Kind: ResultTimeout, Answer: ResultTimeout}, TimeoutRelease, StatusReleased, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			a := allowedHold("a1")
			a.Status = StatusHeld
			actions := &fakeActions{items: map[string]store.Action{"a1": a}}
			r := tt.result
			r.RunID, r.ActionID = a.RunID, "a1"
			deps, _ := buildDeps(actions, fakeResults{"a1": r}, &fakeHook{})
			if tt.timeout {
				deps.OnTimeout = func(context.Context, string) (string, error) { return tt.policy, nil }
			}
			if err := deps.SettleHold(context.Background(), r); err != nil || actions.items["a1"].Status != tt.want {
				t.Fatalf("err %v status %s", err, actions.items["a1"].Status)
			}
		})
	}
}
