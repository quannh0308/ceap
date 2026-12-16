package main

import (
	"context"
	"io/fs"
	"testing"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func holdProposal(gap string) chooser.Proposal {
	return chooser.Proposal{GapID: gap, Subject: gap, Field: "fraud_decision", Kind: "hold", Choice: &chooser.Choice{
		Index: 0, Chosen: chooser.Option{Kind: "hold", PSuccess: 0.9, EV: 0.9, Available: true},
	}}
}

func fraudArbitrateDeps(t *testing.T) (arbitrateDeps, *countingBudgets) {
	t.Helper()
	deps, budgets, _, _ := stubArbitrateDeps(t)
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "fraud-check/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	deps.programs = specPrograms{spec: string(spec)}
	deps.runs = memRunState{runID: {RunID: runID, ProgramID: "fraud-check", Mode: "live", ApprovedBy: "sub-mia"}}
	deps.files = stubFiles{props: []chooser.Proposal{holdProposal("t1"), holdProposal("t2"), askProposal("t3", "o3")}}
	deps.executors = stubExecutors{err: store.ErrExecutorNotConnected}
	return deps, budgets
}

func TestArbitrateSendsBatchHoldsThroughTheHoldBudget(t *testing.T) {
	deps, budgets := fraudArbitrateDeps(t)
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Allowed != 2 || out.Deferred != 0 {
		t.Fatalf("out %+v, err %v", out, err)
	}
	if budgets.used["BUDGET#fraud-check#holds"] != 2 || len(budgets.stored) != 2 {
		t.Fatalf("used %v, stored %v", budgets.used, budgets.stored)
	}
	for _, a := range budgets.stored {
		if a.Kind != "hold" || a.ApprovedBy != "sub-mia" {
			t.Fatalf("action %+v", a)
		}
	}
}

func TestArbitrateHoldErrors(t *testing.T) {
	deps, _ := fraudArbitrateDeps(t)
	deps.files = stubFiles{err: errBoom}
	if _, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err == nil {
		t.Fatal("a failed proposal read must fail")
	}
	deps, _ = fraudArbitrateDeps(t)
	deps.budgets = &countingBudgets{reserve: errBoom}
	if _, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"}); err == nil {
		t.Fatal("a failed reserve must fail")
	}
}
