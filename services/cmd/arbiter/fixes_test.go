package main

import (
	"context"
	"io/fs"
	"testing"

	"github.com/quannh0308/ceap/programs"
	"github.com/quannh0308/ceap/services/internal/arbiter"
	"github.com/quannh0308/ceap/services/internal/chooser"
	"github.com/quannh0308/ceap/services/internal/store"
)

func fixProposal(day string) chooser.Proposal {
	return chooser.Proposal{GapID: day, Subject: day, Field: "partition", Kind: "fix", Choice: &chooser.Choice{
		Index: 0, Chosen: chooser.Option{Kind: "fix", PSuccess: 0.8, EV: 0.8, Available: true},
	}}
}

func TestArbitrateSendsFixesThroughTheRerunBudget(t *testing.T) {
	deps, budgets, _, _ := stubArbitrateDeps(t)
	spec, err := fs.ReadFile(programs.Templates, "data-fix/program.yaml")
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
