package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var t0 = time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)

type fakePrograms struct {
	spec string
	err  error
}

func (f fakePrograms) GetLatestProgram(context.Context, string) (program.Version, error) {
	return program.Version{SpecYAML: f.spec}, f.err
}

type fakeApprovals struct{ ok bool }

func (f fakeApprovals) HasApprovedRun(context.Context, string) (bool, error) { return f.ok, nil }

type fakeRegistry struct {
	version int
	found   bool
}

func (f *fakeRegistry) GetChampion(context.Context, string) (registry.Version, bool, error) {
	return registry.Version{Version: f.version}, f.found, nil
}

type fileLoader struct {
	data  []byte
	opens int
}

func (f *fileLoader) OpenArtifact(context.Context, string) (io.ReadCloser, error) {
	f.opens++
	if f.data == nil {
		return nil, errors.New("no object")
	}
	return io.NopCloser(bytes.NewReader(f.data)), nil
}

type countMetrics struct{ failures int }

func (c *countMetrics) CountLoadFailure(context.Context, string) { c.failures++ }

type fakeState struct {
	actions map[string]store.Action
	used    int
}

func (f *fakeState) Reserve(_ context.Context, r arbiter.Reservation) (arbiter.Outcome, error) {
	if f.used >= r.Keys[0].Cap {
		return arbiter.Outcome{Full: r.Keys[0].PK}, nil
	}
	f.used++
	f.actions[r.Action.ActionID] = r.Action
	return arbiter.Outcome{OK: true}, nil
}

func (f *fakeState) Defer(_ context.Context, a store.Action) (arbiter.Outcome, error) {
	f.actions[a.ActionID] = a
	return arbiter.Outcome{OK: true}, nil
}

func (f *fakeState) Release(context.Context, string, []arbiter.BudgetKey) error { return nil }

func (f *fakeState) Preempt(context.Context, string, []arbiter.BudgetKey, store.Action) (bool, error) {
	return false, nil
}

func (f *fakeState) PutActions(_ context.Context, items []store.Action) (int, error) {
	for i := range items {
		f.actions[items[i].ActionID] = items[i]
	}
	return len(items), nil
}

func (f *fakeState) GetAction(_ context.Context, _, id string) (store.Action, error) {
	return f.actions[id], nil
}

func (f *fakeState) ListRunActions(context.Context, string) ([]store.Action, error) { return nil, nil }

func (f *fakeState) MoveAction(_ context.Context, a *store.Action, from string) (bool, error) {
	if f.actions[a.ActionID].Status != from {
		return false, nil
	}
	f.actions[a.ActionID] = *a
	return true, nil
}

type noEvents struct{}

func (noEvents) Publish(context.Context, string, any) error { return nil }

func readFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func newTestChecker(t *testing.T) (*Checker, *fakeState) {
	t.Helper()
	state := &fakeState{actions: map[string]store.Action{}}
	loader := &fileLoader{data: readFile(t, "../../../fixtures/fraud_model.json")}
	n := 0
	return &Checker{
		Programs: fakePrograms{spec: string(readFile(t, "../../../apps/fraud-check/template/program.yaml"))}, Approvals: fakeApprovals{ok: true},
		Champions: &ChampionCache{Registry: &fakeRegistry{version: 2, found: true}, Loader: loader, Metrics: &countMetrics{}, Now: func() time.Time { return t0 }},
		Budgets:   state, Actions: state,
		Holds: hold.Deps{Actions: state, Events: noEvents{}, Now: func() time.Time { return t0 }},
		NewID: func() string { n++; return fmt.Sprintf("A-%d", n) },
		Now:   func() time.Time { return t0 },
	}, state
}

func fraudPayment(id string) gen.Payment {
	step := 1
	_, _ = fmt.Sscanf(id, "T-%d", &step)
	return gen.Payment{TransactionId: id, NameOrig: "C-55120", Type: gen.TRANSFER, Amount: 181000, OldbalanceOrg: 181000, Step: step}
}

func findSubject(arm chooser.Arm) string {
	for i := 0; ; i++ {
		id := fmt.Sprintf("T-%d", i)
		if chooser.AssignArm("fraud-check", buildPaymentKey(fraudPayment(id)), 0.05) == arm {
			return id
		}
	}
}

func TestBuildPaymentKeyMatchesTheBatchSubject(t *testing.T) {
	p := gen.Payment{Step: 7, NameOrig: "C-9", Amount: 181000.105}
	if got := buildPaymentKey(p); got != "7-C-9-18100011" {
		t.Fatalf("key %q", got)
	}
}
