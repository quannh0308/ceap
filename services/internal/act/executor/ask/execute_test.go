package ask

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"text/template"
	"time"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memActions struct {
	mu      sync.Mutex
	items   map[string]store.Action
	listErr error
	moveErr error
}

func (m *memActions) ListRunActions(context.Context, string) ([]store.Action, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []store.Action
	for _, id := range slices.Sorted(maps.Keys(m.items)) {
		out = append(out, m.items[id])
	}
	return out, m.listErr
}

func (m *memActions) MoveAction(_ context.Context, a *store.Action, from string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.moveErr != nil {
		return false, m.moveErr
	}
	if m.items[a.ActionID].Status != from {
		return false, nil
	}
	m.items[a.ActionID] = *a
	return true, nil
}

type memContacts struct {
	addresses map[string]string
	err       error
}

func (m memContacts) ReadAddresses(context.Context, store.Run, store.Contacts) (map[string]string, error) {
	return m.addresses, m.err
}

type memRecords struct {
	mu      sync.Mutex
	records []chooser.ActionRecord
	err     error
}

func (m *memRecords) PutActionRecords(_ context.Context, r []chooser.ActionRecord) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.records = append(m.records, r...)
	return m.err
}

type memEvents struct {
	mu     sync.Mutex
	events []executedEvent
	err    error
}

func (m *memEvents) Publish(_ context.Context, _ string, detail any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.events = append(m.events, detail.(executedEvent))
	return m.err
}

var liveRun = store.Run{RunID: "01JF3Q8M6Y4K2T9W0B5N7C1D2E", ProgramID: "review-request", ProgramVersion: 1, RunDay: "2026-12-09", Mode: "live"}

func allowedAsk(id, subject, channel string) store.Action {
	return store.Action{
		RunID: liveRun.RunID, ActionID: id, ProgramID: "review-request", GapID: "g" + id, Subject: subject,
		Field: "review_score", Kind: Kind, Status: store.StatusAllowed, Channel: channel, PersonKey: "p" + id,
	}
}

func askConfig() store.ExecutorConfig {
	return store.ExecutorConfig{Channels: map[string]store.Channel{
		"email":   {Enabled: true, From: "asks@shop.example", Contacts: &store.Contacts{Dataset: "c", Key: "order_id", Address: "email"}},
		"sms":     {Enabled: true, Contacts: &store.Contacts{Dataset: "c", Key: "order_id", Address: "phone"}, Body: "Rate {{.Subject}}: {{.AnswerURL}}"},
		"webhook": {Enabled: true, URL: "https://hooks.example/catalog", SecretSet: true},
		"push":    {Reason: ReasonPushMissing},
	}}
}

type harness struct {
	deps    Deps
	actions *memActions
	sender  *fakeSender
	records *memRecords
	events  *memEvents
	sleeps  []time.Duration
}

func newHarness(items ...store.Action) *harness {
	h := &harness{actions: &memActions{items: map[string]store.Action{}}, sender: &fakeSender{}, records: &memRecords{}, events: &memEvents{}}
	for i := range items {
		h.actions.items[items[i].ActionID] = items[i]
	}
	h.deps = Deps{
		Sender: h.sender, Actions: h.actions, Records: h.records, Events: h.events, Stage: "dev",
		Contacts: memContacts{addresses: map[string]string{"o1": "success@simulator.amazonses.com", "o2": "+15555550100"}},
		Secrets:  &fakeSecrets{values: map[string][]byte{"ceap/dev/program/review-request/webhook": []byte("k")}},
		Links: func(a store.Action) (AnswerLinks, error) {
			return AnswerLinks{AnswerURL: "https://api.example/answer?token=" + a.ActionID, OptOutURL: "https://api.example/answer?token=" + a.ActionID + "&optOut=1"}, nil
		},
		Sleep:  func(_ context.Context, d time.Duration) error { h.sleeps = append(h.sleeps, d); return nil },
		Jitter: func(time.Duration) time.Duration { return time.Millisecond },
		Now:    func() time.Time { return fixedNow },
	}
	return h
}

func checkLiveRecord(t *testing.T, r chooser.ActionRecord) {
	t.Helper()
	if r.PersonKey == nil || *r.PersonKey != "pa1" || r.DryRun || r.Status != store.StatusExecuted {
		t.Fatalf("record %+v", r)
	}
}

func TestExecuteAsksSendsOncePerChannel(t *testing.T) {
	h := newHarness(allowedAsk("a1", "o1", "email"), allowedAsk("a2", "o2", "sms"), allowedAsk("a3", "s9", "webhook"), allowedAsk("a4", "o1", "push"))
	other := allowedAsk("a5", "o1", "email")
	other.Kind = "auto_fill"
	h.actions.items["a5"] = other
	got, err := ExecuteAsks(context.Background(), h.deps, liveRun, askConfig())
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(Summary{RunID: liveRun.RunID, Kind: Kind, Executed: 3, Failed: 1}, got); diff != "" {
		t.Fatalf("summary (-want +got):\n%s", diff)
	}
	if len(h.sender.sent) != 3 || h.sender.sent[0].to != "success@simulator.amazonses.com" || !strings.HasPrefix(h.sender.sent[0].body, "A quick question about o1\n") {
		t.Fatalf("sent %+v", h.sender.sent)
	}
	if h.sender.sent[1].body != "Rate o2: https://api.example/answer?token=a2" || !strings.Contains(h.sender.sent[2].body, `"type":"ceap.ask"`) {
		t.Fatalf("sent %+v", h.sender.sent)
	}
	if a := h.actions.items["a4"]; a.Status != store.StatusFailed || a.Reason != ReasonDisabled {
		t.Fatalf("push action %+v", a)
	}
	if a := h.actions.items["a1"]; a.Status != store.StatusExecuted || a.Attempts != 1 || !a.ExecutedAt.Equal(fixedNow) {
		t.Fatalf("email action %+v", a)
	}
	checkLiveRecord(t, h.records.records[0])
	if len(h.records.records) != 4 || h.records.records[3].Note == nil || len(h.events.events) != 2 || h.events.events[1].Status != "failed" {
		t.Fatalf("records %d, events %+v", len(h.records.records), h.events.events)
	}
	again, err := ExecuteAsks(context.Background(), h.deps, liveRun, askConfig())
	if err != nil || again.Executed != 0 || len(h.sender.sent) != 3 {
		t.Fatalf("a rerun sent again: %+v, %v", again, err)
	}
}

func TestExecuteAsksRetriesWithBackoff(t *testing.T) {
	cases := []struct {
		name     string
		status   []int
		errs     []error
		want     string
		attempts int
		sleeps   []time.Duration
	}{
		{"recovers", []int{503, 429, 200}, nil, store.StatusExecuted, 3, []time.Duration{1001 * time.Millisecond, 2001 * time.Millisecond}},
		{"gives up", []int{500, 500, 500, 500}, nil, store.StatusFailed, 4, []time.Duration{1001 * time.Millisecond, 2001 * time.Millisecond, 4001 * time.Millisecond}},
		{"no retry on 4xx", []int{404}, nil, store.StatusFailed, 1, nil},
		{"no retry on 3xx", []int{302}, nil, store.StatusFailed, 1, nil},
		{"transport errors", nil, []error{ErrRetryable, nil}, store.StatusExecuted, 2, []time.Duration{1001 * time.Millisecond}},
		{"plain error", nil, []error{errBoom}, store.StatusFailed, 1, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(allowedAsk("a1", "s1", "webhook"))
			h.sender.status, h.sender.errs = c.status, c.errs
			if _, err := ExecuteAsks(context.Background(), h.deps, liveRun, askConfig()); err != nil {
				t.Fatal(err)
			}
			a := h.actions.items["a1"]
			if a.Status != c.want || a.Attempts != c.attempts || h.sender.attempts != c.attempts {
				t.Fatalf("action %+v, attempts %d", a, h.sender.attempts)
			}
			if diff := cmp.Diff(c.sleeps, h.sleeps); diff != "" {
				t.Fatalf("sleeps (-want +got):\n%s", diff)
			}
		})
	}
}

func TestExecuteAsksMarksMissingContactsAndCancelledSleeps(t *testing.T) {
	h := newHarness(allowedAsk("a1", "nobody", "email"), allowedAsk("a2", "s1", "webhook"))
	h.sender.status = []int{503}
	h.deps.Sleep = func(context.Context, time.Duration) error { return context.Canceled }
	if _, err := ExecuteAsks(context.Background(), h.deps, liveRun, askConfig()); err != nil {
		t.Fatal(err)
	}
	if a := h.actions.items["a1"]; a.Status != store.StatusFailed || a.Reason != ReasonNoContact || a.Attempts != 0 {
		t.Fatalf("email action %+v", a)
	}
	if a := h.actions.items["a2"]; a.Status != store.StatusFailed || a.Reason != context.Canceled.Error() {
		t.Fatalf("webhook action %+v", a)
	}
}

func TestExecuteAsksErrors(t *testing.T) {
	cases := []struct {
		name   string
		change func(*harness, *store.ExecutorConfig)
		want   error
	}{
		{"list", func(h *harness, _ *store.ExecutorConfig) { h.actions.listErr = errBoom }, errBoom},
		{"contacts", func(h *harness, _ *store.ExecutorConfig) { h.deps.Contacts = memContacts{err: errBoom} }, errBoom},
		{"secret", func(h *harness, _ *store.ExecutorConfig) { h.deps.Secrets = &fakeSecrets{values: map[string][]byte{}} }, errBoom},
		{"move", func(h *harness, _ *store.ExecutorConfig) { h.actions.moveErr = errBoom }, errBoom},
		{"records", func(h *harness, _ *store.ExecutorConfig) { h.records.err = errBoom }, errBoom},
		{"events", func(h *harness, _ *store.ExecutorConfig) { h.events.err = errBoom }, errBoom},
		{"template", func(_ *harness, c *store.ExecutorConfig) {
			ch := c.Channels["email"]
			ch.Subject = "{{.Nope"
			c.Channels["email"] = ch
		}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(allowedAsk("a1", "o1", "email"), allowedAsk("a2", "s1", "webhook"))
			cfg := askConfig()
			c.change(h, &cfg)
			_, err := ExecuteAsks(context.Background(), h.deps, liveRun, cfg)
			if (c.want != nil && !errors.Is(err, c.want)) || err == nil {
				t.Fatalf("err = %v", err)
			}
		})
	}
	h := newHarness()
	if got, err := ExecuteAsks(context.Background(), h.deps, liveRun, askConfig()); err != nil || got.Executed != 0 {
		t.Fatalf("no actions: %+v, %v", got, err)
	}
}

func TestRenderAskFailsOnBadLinks(t *testing.T) {
	h := newHarness(allowedAsk("a1", "o1", "email"))
	h.deps.Links = func(store.Action) (AnswerLinks, error) { return AnswerLinks{}, errBoom }
	if _, err := ExecuteAsks(context.Background(), h.deps, liveRun, askConfig()); err != nil {
		t.Fatal(err)
	}
	if a := h.actions.items["a1"]; a.Status != store.StatusFailed || a.Reason != "boom" {
		t.Fatalf("action %+v", a)
	}
	tpl := template.Must(template.New("x").Option("missingkey=error").Parse("{{.Missing}}"))
	if _, err := renderAsk(tpl, store.Action{}, AnswerLinks{}); err == nil {
		t.Fatal("an unknown field must fail")
	}
}

func countSends(sent []sent, n int) map[string]int {
	seen := map[string]int{}
	for _, s := range sent {
		for i := range n {
			if strings.Contains(s.body, fmt.Sprintf(`"actionId":"a%d"`, i)) {
				seen[fmt.Sprintf("a%d", i)]++
			}
		}
	}
	return seen
}

func TestOneSendPerActionID(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(1, 6).Draw(t, "actions")
		var items []store.Action
		for i := range n {
			items = append(items, allowedAsk(fmt.Sprintf("a%d", i), "s1", "webhook"))
		}
		h := newHarness(items...)
		var wg sync.WaitGroup
		for range rapid.IntRange(1, 5).Draw(t, "invocations") {
			wg.Go(func() { _, _ = ExecuteAsks(context.Background(), h.deps, liveRun, askConfig()) })
		}
		wg.Wait()
		seen := countSends(h.sender.sent, n)
		for id, count := range seen {
			if count > 1 {
				t.Fatalf("action %s was sent %d times", id, count)
			}
		}
		if len(seen) != n {
			t.Fatalf("sent %d of %d actions", len(seen), n)
		}
	})
}

func TestExecuteAsksInReplayModeRecordsWithoutSending(t *testing.T) {
	h := newHarness(allowedAsk("a1", "o1", "email"), allowedAsk("a2", "s9", "push"))
	cfg := askConfig()
	cfg.Replay = store.Replay{Enabled: true, OrganicFactor: 0.1}
	got, err := ExecuteAsks(context.Background(), h.deps, liveRun, cfg)
	if err != nil || got.Executed != 2 || len(h.sender.sent) != 0 {
		t.Fatalf("summary %+v, sent %d, err %v", got, len(h.sender.sent), err)
	}
	for _, id := range []string{"a1", "a2"} {
		if a := h.actions.items[id]; a.Status != store.StatusExecuted || a.Channel != ChannelReplay || a.Attempts != 0 {
			t.Fatalf("action %+v", a)
		}
	}
}
