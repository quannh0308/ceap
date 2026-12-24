package api

import (
	"context"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
)

type fakeNavReads struct{ fakeHomeReads }

func (fakeNavReads) GetPipeline(_ context.Context, r gen.GetPipelineRequestObject) (gen.GetPipelineResponseObject, error) {
	last := time.Date(2026, 12, 20, 23, 22, 0, 0, time.UTC)
	return gen.GetPipeline200JSONResponse{Id: r.Id, ColdStart: []gen.StepCard{
		{Name: "Clean and resolve", State: "attention", Runs: &gen.StepRuns{Last: &last}},
		{Name: "Problem framing", State: "attention"},
	}}, nil
}

func (fakeNavReads) GetFlows(_ context.Context, r gen.GetFlowsRequestObject) (gen.GetFlowsResponseObject, error) {
	link := "brain"
	return gen.GetFlows200JSONResponse{Id: r.Id, Flows: []gen.Flow{{State: gen.FlowStateLive, Steps: []gen.FlowStep{{Name: "Accept it in What CEAP learned", State: gen.FlowStepStateWaitingForYou, Link: &link}}}}}, nil
}

func (fakeNavReads) GetDataBrief(_ context.Context, r gen.GetDataBriefRequestObject) (gen.GetDataBriefResponseObject, error) {
	v := 2
	return gen.GetDataBrief200JSONResponse{Id: r.Id, Mode: "brief", Version: &v}, nil
}

func (fakeNavReads) ListDataProposals(_ context.Context, r gen.ListDataProposalsRequestObject) (gen.ListDataProposalsResponseObject, error) {
	return gen.ListDataProposals200JSONResponse{Id: r.Id, Proposals: []gen.GoalProposal{{State: "open"}, {State: "accepted"}},
		Tally: &gen.ActionTally{Person: 3, Blocked: 1}}, nil
}

func (fakeNavReads) ListDatasetProducts(_ context.Context, _ gen.ListDatasetProductsRequestObject) (gen.ListDatasetProductsResponseObject, error) {
	return gen.ListDatasetProducts404JSONResponse{}, nil
}

func (fakeNavReads) GetDatasetCustomers(_ context.Context, r gen.GetDatasetCustomersRequestObject) (gen.GetDatasetCustomersResponseObject, error) {
	return gen.GetDatasetCustomers200JSONResponse{Id: r.Id, State: "ready", People: 4338}, nil
}

func (fakeNavReads) GetDataBrain(_ context.Context, r gen.GetDataBrainRequestObject) (gen.GetDataBrainResponseObject, error) {
	return gen.GetDataBrain200JSONResponse{Id: r.Id, Models: []gen.LearnedModel{{State: "champion"}, {State: "rejected"}}}, nil
}

func TestFamilyNavCountsEachPartAndLeavesOutTheStepThatRan(t *testing.T) {
	resp, err := (&Server{reads: fakeNavReads{}}).GetFamilyNav(context.Background(), gen.GetFamilyNavRequestObject{Id: "telco"})
	if err != nil {
		t.Fatal(err)
	}
	n := gen.FamilyNav(resp.(gen.GetFamilyNav200JSONResponse))
	want := map[string]*string{"pipeline": optionalText("2 need you: Accept it in What CEAP learned, Problem framing"), "proposals": optionalText("1 open"),
		"brief": optionalText("v2"), "customers": optionalText("4,338"), "actions": optionalText("4"), "brain": optionalText("1 in use")}
	got := map[string]*string{"pipeline": n.Pipeline, "proposals": n.Proposals, "brief": n.Brief, "customers": n.Customers, "actions": n.Actions, "brain": n.Brain}
	for k, w := range want {
		if got[k] == nil || *got[k] != *w {
			t.Errorf("%s = %v, want %q", k, got[k], *w)
		}
	}
	if n.Products != nil {
		t.Errorf("products = %q, want none when the read fails", *n.Products)
	}
}

func TestFinderStateSaysAtMostForAnUpperBar(t *testing.T) {
	run := findings.Run{Finder: findings.Changes, Version: 2, State: "succeeded", At: "2026-12-21T10:38:00Z", Judge: &findings.Judge{Name: "move", Value: 0, Bar: 1, Passed: true}}
	got := finderState(findings.Changes, []findings.Run{run}, []findings.Run{run})
	if got.State != gen.FinderStateStatePassed || got.Note == nil || *got.Note != "score 0.00, at most 1.00" {
		t.Errorf("got %v %v", got.State, got.Note)
	}
	skip := findings.Run{Finder: findings.Forecast, State: "skipped", Skip: "this data has no time column"}
	if got := finderState(findings.Forecast, []findings.Run{skip}, []findings.Run{skip}); got.State != gen.FinderStateStateSkipped {
		t.Errorf("skip state %v", got.State)
	}
	if got := finderState(findings.Forecast, nil, nil); got.State != gen.FinderStateStateNotRun {
		t.Errorf("no run state %v", got.State)
	}
}
