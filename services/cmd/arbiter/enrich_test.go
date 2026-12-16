package main

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
)

type fakeEnrich struct{ summary *chooser.EnrichSummary }

func (f fakeEnrich) EstimateGaps(_ context.Context, _ chooser.RunRef, _ program.Action, gaps []chooser.Gap) (map[string]chooser.Estimate, error) {
	out := map[string]chooser.Estimate{}
	for _, g := range gaps {
		out[g.GapID] = chooser.Estimate{Applies: true, Confidence: 0.9, Value: "v", Source: "grounded in 1 passages"}
	}
	return out, nil
}

func (f fakeEnrich) Summarize([]chooser.Proposal) *chooser.EnrichSummary { return f.summary }

func TestEnrichIsEstimatedOnlyWhenTheProgramUsesIt(t *testing.T) {
	deps, _, _, _ := buildDeps(t, 1)
	summary := &chooser.EnrichSummary{Calls: 3, SpentUSD: 0.0006}
	deps.newEnrich = func(program.Spec) enrichEstimator { return fakeEnrich{summary: summary} }
	_, grounded, est := buildEstimators(deps, program.Spec{Actions: []program.Action{{Kind: "ask"}}})
	if grounded != nil || est["enrich"] != nil {
		t.Fatal("enrich without an enrich action")
	}
	_, grounded, est = buildEstimators(deps, program.Spec{Actions: []program.Action{{Kind: "enrich"}}})
	if grounded == nil || est["enrich"] == nil || est["auto_fill"] == nil {
		t.Fatalf("estimators %v", est)
	}
	input := chooser.PreviewInput{Cost: chooser.Cost{PaidAPICalls: 1}}
	addEnrichSummary(&input, grounded)
	if input.Enrich != summary || input.Cost.ModelUSD != 0.0006 || input.Cost.PaidAPICalls != 4 {
		t.Fatalf("input %+v", input)
	}
	addEnrichSummary(&input, nil)
	if input.Enrich != summary {
		t.Fatal("a nil estimator changed the summary")
	}
}
