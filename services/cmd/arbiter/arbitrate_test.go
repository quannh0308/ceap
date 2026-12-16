package main

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var errBoom = errors.New("boom")

type memRunState map[string]store.Run

func (m memRunState) GetRun(_ context.Context, id string) (store.Run, error) {
	r, ok := m[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	return r, nil
}

func (m memRunState) UpdateRunStatus(context.Context, string, string, *chooser.Preview, string, string) error {
	return nil
}

type specPrograms struct{ spec string }

func (s specPrograms) PutProgramVersion(context.Context, program.Version) error { return nil }

func (s specPrograms) GetLatestProgram(context.Context, string) (program.Version, error) {
	return program.Version{}, nil
}

func (s specPrograms) GetProgramVersion(_ context.Context, id string, v int) (program.Version, error) {
	return program.Version{ID: id, Version: v, SpecYAML: s.spec, GapsSQL: "SELECT 1"}, nil
}

type stubExecutors struct {
	cfg store.ExecutorConfig
	err error
}

func (s stubExecutors) GetExecutorConfig(context.Context, string, string) (store.ExecutorConfig, error) {
	return s.cfg, s.err
}

type stubFiles struct {
	props []chooser.Proposal
	err   error
}

func (s stubFiles) ReadProposalFile(context.Context, string, string) ([]chooser.Proposal, error) {
	return s.props, s.err
}

type stubContacts struct {
	addresses map[string]string
	err       error
	reads     int
}

func (s *stubContacts) ReadAddresses(context.Context, store.Run, store.Contacts) (map[string]string, error) {
	s.reads++
	return s.addresses, s.err
}

type stubOptOuts struct {
	out map[string]bool
	err error
}

func (s stubOptOuts) FindOptedOut(context.Context, string, []string) (map[string]bool, error) {
	return s.out, s.err
}

type countingBudgets struct {
	used    map[string]int
	stored  map[string]store.Action
	reserve error
}

func (c *countingBudgets) Reserve(_ context.Context, r arbiter.Reservation) (arbiter.Outcome, error) {
	if c.reserve != nil {
		return arbiter.Outcome{}, c.reserve
	}
	for _, k := range r.Keys {
		if c.used[k.PK] >= k.Cap {
			return arbiter.Outcome{Full: k.PK}, nil
		}
	}
	for _, k := range r.Keys {
		c.used[k.PK]++
	}
	c.stored[r.Action.ActionID] = r.Action
	return arbiter.Outcome{OK: true}, nil
}

func (c *countingBudgets) Release(context.Context, string, []arbiter.BudgetKey) error { return nil }

func (c *countingBudgets) Preempt(context.Context, string, []arbiter.BudgetKey, store.Action) (bool, error) {
	return false, nil
}

func (c *countingBudgets) Defer(_ context.Context, a store.Action) (arbiter.Outcome, error) {
	c.stored[a.ActionID] = a
	return arbiter.Outcome{OK: true}, nil
}

type stubPutter struct {
	put []store.Action
	err error
}

func (s *stubPutter) PutActions(_ context.Context, items []store.Action) (int, error) {
	s.put = append(s.put, items...)
	return len(items), s.err
}

func askProposal(gap, subject string) chooser.Proposal {
	return chooser.Proposal{GapID: gap, Subject: subject, Field: "review_score", Kind: "ask", Choice: &chooser.Choice{
		Index: 0, Chosen: chooser.Option{Kind: "ask", PSuccess: 0.2, Cost: 0.1, EV: 0.1, Available: true},
	}}
}

func stubArbitrateDeps(t *testing.T) (arbitrateDeps, *countingBudgets, *stubPutter, *fakePublisher) {
	t.Helper()
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "review-request/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	run := store.Run{RunID: runID, ProgramID: "review-request", Mode: "live", RunDay: "2026-12-09", ProgramVersion: 1, ApprovedBy: "sub-mia"}
	cfg := store.ExecutorConfig{Channels: map[string]store.Channel{"email": {Enabled: true, Contacts: &store.Contacts{Dataset: "c", Key: "order_id", Address: "email"}}}}
	props := []chooser.Proposal{askProposal("g1", "o1"), askProposal("g2", "o2"), askProposal("g3", "o3"), askProposal("g4", "o4"), {GapID: "g5", Kind: "ask"}}
	addresses := map[string]string{"o1": "a@example.com", "o2": "a@example.com", "o3": "b@example.com", "o4": "c@example.com"}
	budgets, putter, events := &countingBudgets{used: map[string]int{}, stored: map[string]store.Action{}}, &stubPutter{}, &fakePublisher{}
	props = append(props, askProposal("g6", "nobody"))
	return arbitrateDeps{
		runs: memRunState{runID: run}, programs: specPrograms{spec: string(spec)}, executors: stubExecutors{cfg: cfg},
		files: stubFiles{props: props}, contacts: &stubContacts{addresses: addresses}, optOuts: stubOptOuts{out: map[string]bool{"key:c@example.com": true}},
		budgets: budgets, actions: putter, events: events, personKey: func(a string) string { return "key:" + a },
		batches: &memBatches{ids: map[string][]string{}}, batchSize: 500, limits: readChannelLimits(loadCatalog(t)), share: 0.5,
		now: func() time.Time { return time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC) },
	}, budgets, putter, events
}

func TestArbitrateAllowsOneAskPerPersonPerDay(t *testing.T) {
	deps, budgets, putter, events := stubArbitrateDeps(t)
	out, err := newHandler(chooseDeps{}, deps)(context.Background(), chooseInput{RunID: runID, Mode: "live", Step: StepArbitrate})
	if err != nil {
		t.Fatal(err)
	}
	want := arbitrateOutput{RunID: runID, Mode: "live", Allowed: 2, Deferred: 1, OptedOut: 1, NoContact: 1, Batches: 1}
	if out != want {
		t.Fatalf("output %+v", out)
	}
	if a := budgets.stored[deferredID(budgets)]; a.Reason != "BUDGET#shared#person:key:a@example.com" || a.Channel != "email" || a.ApprovedBy != "sub-mia" {
		t.Fatalf("deferred action %+v", a)
	}
	if len(putter.put) != 1 || putter.put[0].Reason != "no_contact" || putter.put[0].Status != store.StatusFailed {
		t.Fatalf("no-contact actions %+v", putter.put)
	}
	if events.sent[0] != "ActionsArbitrated" || events.sent[1].(actionsArbitrated).Allowed != 2 {
		t.Fatalf("events %v", events.sent)
	}
}

func deferredID(b *countingBudgets) string {
	for id := range b.stored {
		if b.stored[id].Status == store.StatusDeferred {
			return id
		}
	}
	return ""
}

func TestArbitrateWithoutAConnectedExecutor(t *testing.T) {
	deps, _, _, events := stubArbitrateDeps(t)
	deps.executors = stubExecutors{err: store.ErrExecutorNotConnected}
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Allowed != 0 || len(events.sent) != 2 {
		t.Fatalf("out %+v, err %v", out, err)
	}
}

func TestArbitrateErrors(t *testing.T) {
	cases := []struct {
		name string
		edit func(*arbitrateDeps)
	}{
		{"executor read", func(d *arbitrateDeps) { d.executors = stubExecutors{err: errBoom} }},
		{"proposals", func(d *arbitrateDeps) { d.files = stubFiles{err: errBoom} }},
		{"contacts", func(d *arbitrateDeps) { d.contacts = &stubContacts{err: errBoom} }},
		{"opt-outs", func(d *arbitrateDeps) { d.optOuts = stubOptOuts{err: errBoom} }},
		{"budgets", func(d *arbitrateDeps) { d.budgets = &countingBudgets{reserve: errBoom} }},
		{"no-contact put", func(d *arbitrateDeps) { d.actions = &stubPutter{err: errBoom} }},
		{"events", func(d *arbitrateDeps) { d.events = &fakePublisher{err: errBoom} }},
		{"batch write", func(d *arbitrateDeps) { d.batches = &memBatches{err: errBoom} }},
		{"manifest write", func(d *arbitrateDeps) { d.batches = &memBatches{ids: map[string][]string{}, manifestErr: errBoom} }},
		{"unknown run", func(d *arbitrateDeps) { d.runs = memRunState{} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, _, _, _ := stubArbitrateDeps(t)
			c.edit(&deps)
			if _, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestArbitrateUsesTheWebhookURLAsThePerson(t *testing.T) {
	deps, budgets, _, _ := stubArbitrateDeps(t)
	spec := "program: catalog-fill\ndataset: online_retail\ngaps: gaps.sql\nsubject: stock_code\nactions:\n  - kind: ask\n    who: owner\n    channel: webhook\n" +
		"arbitration:\n  budget:\n    asks_per_owner_per_day: 2\nholdout: 0.1\nsuccess: answered\n"
	deps.programs = specPrograms{spec: spec}
	deps.executors = stubExecutors{cfg: store.ExecutorConfig{Channels: map[string]store.Channel{"webhook": {Enabled: true, URL: "https://hooks.example"}}}}
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Allowed != 2 || out.Deferred != 3 || budgets.used["BUDGET#review-request#owner:key:https://hooks.example"] != 2 {
		t.Fatalf("out %+v, err %v, used %v", out, err, budgets.used)
	}
}

func TestArbitrateReplaysAnAskWithoutAContact(t *testing.T) {
	cases := []struct {
		name     string
		contacts *store.Contacts
	}{
		{"no contacts dataset", nil},
		{"subject missing from contacts", &store.Contacts{Dataset: "c", Key: "order_id", Address: "email"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, budgets, putter, _ := stubArbitrateDeps(t)
			cfg := store.ExecutorConfig{Replay: store.Replay{Enabled: true}, Channels: map[string]store.Channel{"email": {Enabled: true, Contacts: c.contacts}}}
			deps.executors = stubExecutors{cfg: cfg}
			deps.files = stubFiles{props: []chooser.Proposal{askProposal("g1", "o1"), askProposal("g9", "nobody")}}
			out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
			if err != nil || out.NoContact != 0 || out.Allowed != 2 || len(putter.put) != 0 {
				t.Fatalf("out %+v, err %v, failed %v", out, err, putter.put)
			}
			if budgets.used["BUDGET#shared#person:key:replay:nobody"] != 1 {
				t.Fatalf("used %v", budgets.used)
			}
		})
	}
}
