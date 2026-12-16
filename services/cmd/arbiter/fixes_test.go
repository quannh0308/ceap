package main

import (
	"context"
	"io/fs"
	"testing"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func fixProposal(day string) chooser.Proposal {
	return chooser.Proposal{GapID: day, Subject: day, Field: "partition", Kind: "fix", Choice: &chooser.Choice{
		Index: 0, Chosen: chooser.Option{Kind: "fix", PSuccess: 0.8, EV: 0.8, Available: true},
	}}
}

func TestArbitrateSendsFixesThroughTheRerunBudget(t *testing.T) {
	deps, budgets, _, _ := stubArbitrateDeps(t)
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "data-fix/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	deps.programs = specPrograms{spec: string(spec)}
	deps.runs = memRunState{runID: {RunID: runID, ProgramID: "data-fix", Mode: "live", ApprovedBy: "sub-mia"}}
	deps.files = stubFiles{props: []chooser.Proposal{fixProposal("2026-01-05"), fixProposal("2026-01-10"), fixProposal("2026-01-11")}}
	deps.executors = stubExecutors{err: store.ErrExecutorNotConnected}
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Allowed != 2 || out.Deferred != 1 {
		t.Fatalf("out %+v, err %v", out, err)
	}
	if budgets.used[arbiter.RerunsRunningPK] != 2 || budgets.used[arbiter.RerunsPerDayPK] != 2 {
		t.Fatalf("used %v", budgets.used)
	}
	reasons := map[string]int{}
	for _, a := range budgets.stored {
		reasons[a.Reason]++
	}
	if reasons[arbiter.ReasonRerunsFull] != 1 {
		t.Fatalf("reasons %v", reasons)
	}
}

func TestArbitrateAllowsRoutesWithTheGapDetail(t *testing.T) {
	deps, budgets, _, _ := stubArbitrateDeps(t)
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "data-fix/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	deps.programs = specPrograms{spec: string(spec)}
	deps.runs = memRunState{runID: {RunID: runID, ProgramID: "data-fix", Mode: "live", ApprovedBy: "sub-mia"}}
	route := chooser.Proposal{GapID: "g1", Subject: "2026-01-10", Field: "partition", Kind: "route", Value: `{"reason":"missing"}`,
		Choice: &chooser.Choice{Index: 1, Chosen: chooser.Option{Kind: "route", Available: true}}}
	deps.files = stubFiles{props: []chooser.Proposal{route}}
	deps.executors = stubExecutors{err: store.ErrExecutorNotConnected}
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Allowed != 1 {
		t.Fatalf("out %+v, err %v", out, err)
	}
	for _, a := range budgets.stored {
		if a.Value != `{"reason":"missing"}` || a.Status != store.StatusAllowed {
			t.Fatalf("stored %+v", a)
		}
	}
	if len(budgets.stored) != 1 {
		t.Fatalf("stored %d", len(budgets.stored))
	}
}

func TestArbitrateAllowsHandOffsWithoutABudget(t *testing.T) {
	deps, budgets, _, _ := stubArbitrateDeps(t)
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "customer-value/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	deps.programs = specPrograms{spec: string(spec)}
	deps.runs = memRunState{runID: {RunID: runID, ProgramID: "customer-value", Mode: "live", ApprovedBy: "sub-mia"}}
	var props []chooser.Proposal
	for _, id := range []string{"C1", "C2", "C3"} {
		props = append(props, chooser.Proposal{GapID: id, Subject: id, Field: "win_back", Kind: "hand_off", Value: `{"reason":"r","tier":"at_risk"}`,
			Choice: &chooser.Choice{Chosen: chooser.Option{Kind: "hand_off", Available: true}}})
	}
	deps.files = stubFiles{props: props}
	deps.executors = stubExecutors{err: store.ErrExecutorNotConnected}
	out, err := arbitrateRun(context.Background(), deps, chooseInput{RunID: runID, Mode: "live"})
	if err != nil || out.Allowed != 3 || len(budgets.used) != 0 {
		t.Fatalf("out %+v, used %v, err %v", out, budgets.used, err)
	}
}
