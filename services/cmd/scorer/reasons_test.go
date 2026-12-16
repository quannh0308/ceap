package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestCheckPaymentReasons(t *testing.T) {
	treated, heldOut := findSubject(chooser.ArmTreated), findSubject(chooser.ArmHoldout)
	small := gen.Payment{TransactionId: treated, NameOrig: "C-1", Type: gen.PAYMENT, Amount: 20, OldbalanceOrg: 500, NewbalanceOrig: 480, OldbalanceDest: 3, Step: 1}
	tests := []struct {
		name     string
		edit     func(*Checker, *fakeState)
		payment  gen.Payment
		decision gen.CheckDecisionDecision
		reason   string
		status   string
	}{
		{"above", func(*Checker, *fakeState) {}, fraudPayment(treated), gen.Hold, ReasonAbove, hold.StatusHeld},
		{"below", func(*Checker, *fakeState) {}, small, gen.Allow, ReasonBelow, ""},
		{"holdout", func(*Checker, *fakeState) {}, fraudPayment(heldOut), gen.Allow, ReasonHoldout, chooser.StatusHeldOut},
		{"not approved", func(c *Checker, _ *fakeState) { c.Approvals = fakeApprovals{} }, fraudPayment(treated), gen.Allow, ReasonNotApproved, ""},
		{"budget full", func(_ *Checker, s *fakeState) { s.used = 500 }, fraudPayment(treated), gen.Allow, ReasonBudgetFull, store.StatusDeferred},
		{"no champion", func(c *Checker, _ *fakeState) { c.Champions.Registry = &fakeRegistry{} }, fraudPayment(treated), gen.Allow, ReasonScoringError, ""},
		{"error holds", func(c *Checker, _ *fakeState) {
			c.Champions.Registry = &fakeRegistry{}
			c.Programs = fakePrograms{spec: strings.Replace(c.Programs.(fakePrograms).spec, "on_error: allow", "on_error: hold", 1)}
		}, fraudPayment(treated), gen.Hold, ReasonScoringError, hold.StatusHeld},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, state := newTestChecker(t)
			tt.edit(c, state)
			d, err := c.CheckPayment(context.Background(), "fraud-check", tt.payment)
			if err != nil || d.Decision != tt.decision || string(d.Reason) != tt.reason {
				t.Fatalf("decision %+v err %v", d, err)
			}
			checkStored(t, state, d, tt.status)
		})
	}
}

func checkStored(t *testing.T, state *fakeState, d gen.CheckDecision, status string) {
	t.Helper()
	if status == "" {
		if len(state.actions) != 0 {
			t.Fatalf("actions = %+v", state.actions)
		}
		return
	}
	if len(state.actions) != 1 {
		t.Fatalf("actions = %+v", state.actions)
	}
	for id := range state.actions {
		a := state.actions[id]
		if a.Status != status || a.RunID != "online-2026-12-01" || (d.ActionId != nil && *d.ActionId != id) {
			t.Fatalf("action %s = %+v", id, a)
		}
	}
}

func TestCheckPaymentScoresWithTheChampion(t *testing.T) {
	c, _ := newTestChecker(t)
	d, err := c.CheckPayment(context.Background(), "fraud-check", fraudPayment(findSubject(chooser.ArmTreated)))
	if err != nil || d.ModelVersion != 2 || d.Score < 0.89 || d.Score > 0.91 {
		t.Fatalf("decision %+v err %v", d, err)
	}
}

func TestCheckPaymentProgramErrors(t *testing.T) {
	tests := []struct {
		name     string
		programs fakePrograms
		want     error
	}{
		{"not found", fakePrograms{err: program.ErrProgramNotFound}, dataset.ErrNotFound},
		{"broken", fakePrograms{spec: "program: [x"}, program.ErrInvalidProgram},
		{"no hold", fakePrograms{spec: "program: review-request\nactions: [{ kind: ask }]\n"}, dataset.ErrNotFound},
		{"store down", fakePrograms{err: errors.New("boom")}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c, _ := newTestChecker(t)
			c.Programs = tt.programs
			_, err := c.CheckPayment(context.Background(), "fraud-check", fraudPayment("T-1"))
			if err == nil || (tt.want != nil && !errors.Is(err, tt.want)) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestChampionCacheReloadsAtMostEveryMinute(t *testing.T) {
	c, _ := newTestChecker(t)
	now := t0
	cache := c.Champions
	cache.Now = func() time.Time { return now }
	loader := cache.Loader.(*fileLoader)
	registry := cache.Registry.(*fakeRegistry)
	for _, step := range []time.Duration{0, 30 * time.Second, 61 * time.Second} {
		now = t0.Add(step)
		if _, v, err := cache.Read(context.Background(), "fraud-risk"); err != nil || v != 2 {
			t.Fatalf("read at %v: version %d err %v", step, v, err)
		}
	}
	if loader.opens != 1 {
		t.Fatalf("opens = %d", loader.opens)
	}
	registry.version, loader.data, now = 3, nil, now.Add(2*time.Minute)
	if _, v, err := cache.Read(context.Background(), "fraud-risk"); err != nil || v != 2 {
		t.Fatalf("a failed load must keep version 2: %d %v", v, err)
	}
	if cache.Metrics.(*countMetrics).failures != 1 {
		t.Fatal("a failed load must count ScorerLoadFailed")
	}
}

func TestBuildFraudFeatures(t *testing.T) {
	got := buildFraudFeatures(gen.Payment{Type: gen.CASHOUT, Amount: 5, OldbalanceOrg: 6, NewbalanceOrig: 1, OldbalanceDest: 2, NewbalanceDest: 7})
	want := map[string]float64{
		"avg_amount": 5, "avg_old_balance_orig": 6, "avg_new_balance_orig": 1, "avg_old_balance_dest": 2,
		"avg_new_balance_dest": 7, "avg_is_transfer": 0, "avg_is_cash_out": 1,
	}
	for k, v := range want {
		if got[k] != v {
			t.Fatalf("%s = %v, want %v", k, got[k], v)
		}
	}
}
