package pipeline

import (
	"context"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestARecipeFlowReadsItsVerdictFunnelAndHonestTicksFromTheRunRecord(t *testing.T) {
	ended := flowNow.Add(-50 * time.Minute)
	practice := mr.Run{Flow: mr.FlowScore, RunID: "p2", State: mr.RunPassed, StartedAt: flowNow.Add(-time.Hour), EndedAt: &ended,
		Input: mr.FlowInput{Mode: mr.ModePractice, ModelVersion: 2},
		Blocks: map[string]mr.BlockState{
			mr.BlockScore:   {State: "passed", In: 900, Out: 450, Sentence: "Scored 450 orders.", OutputKey: "recipe-runs/p2/score.json", Ran: &mr.Ran{Kind: "lambda", Resource: "ceap-dev-blockrun", Tables: map[string]string{"scores": "ds_f__scores_r"}}},
			mr.BlockStore:   {State: "passed", In: 450, Out: 450, Sentence: "Stored 450 scored orders."},
			mr.BlockMonitor: {State: "passed", Sentence: "On 3 days the score is off by 2%."},
			mr.BlockFilter:  {State: "passed", In: 450, Out: 400, Rejected: 50, Sentence: "Kept 400 of 450 orders.", Ran: &mr.Ran{Reasons: map[string]int64{"rule:big_orders": 30, "opted_out": 20}}},
			mr.BlockSelect:  {State: "passed", In: 400, Out: 10, Sentence: "Picked 10 of 400 orders."},
			mr.BlockArm:     {State: "passed", In: 10, Out: 20, Sentence: "Wrote the list: 10 treated and 10 held out. It added 10 held-out orders."},
			mr.BlockSend:    {State: "passed", In: 20, Sentence: "Practice: nothing was sent.", Ran: &mr.Ran{Facts: map[string]string{"practice": "true", "sent": "0"}}},
			mr.BlockMeasure: {State: "passed", Verdict: "lost", Sentence: "The picked orders were 3% slower. This is worse than the baseline.", Ran: &mr.Ran{Kind: "glue", Resource: "ceap-dev-recipe"}},
		}}
	older := mr.Run{Flow: mr.FlowScore, RunID: "p1", State: mr.RunFailed, StartedAt: flowNow.Add(-26 * time.Hour), Input: mr.FlowInput{Mode: mr.ModePractice}}
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "f"}, Now: flowNow, Engineer: true, Recipes: []RecipeFlow{{
		ID: "r", Title: "Slow orders", Units: "orders", Rules: map[string]string{"big_orders": "items >= 2"}, Runs: []mr.Run{practice, older},
	}}}
	f := recipeFlowNamed(ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in), "recipe-score:r")
	checkFlowView(t, f)
	checkStepRecords(t, f)
}

func checkFlowView(t *testing.T, f *Flow) {
	t.Helper()
	if f == nil || f.Verdict == nil || f.Verdict.Tone != ToneBad || f.Verdict.Next == "" {
		t.Fatalf("verdict %+v", f)
	}
	if f.Model == nil || f.Model.Name != "model version 2" || f.Model.Link != "/data/f/recipes/r?block=train" {
		t.Fatalf("model %+v", f.Model)
	}
	if len(f.History) != 2 || f.History[0].Words != "practice, picked 10, worse than the baseline" || f.History[1].Words != "practice, failed" {
		t.Fatalf("history %+v", f.History)
	}
	if len(f.Triggers) != 1 || f.Triggers[0].Words != "When you press Run" {
		t.Fatalf("a recipe with no schedule lists a schedule trigger %+v", f.Triggers)
	}
}

func checkStepRecords(t *testing.T, f *Flow) {
	t.Helper()
	filter, send, score, measure := stepOf(f, mr.BlockFilter), stepOf(f, mr.BlockSend), stepOf(f, mr.BlockScore), stepOf(f, mr.BlockMeasure)
	if filter.Group != GroupChoose || !filter.Counted || filter.Rejected != 50 || len(filter.Reasons) != 2 || filter.Reasons[0].Words != `break the rule "items is at least 2"` || filter.Reasons[1].Words != "opted out" {
		t.Fatalf("filter %+v", filter)
	}
	if send.State != StepSkippedInDry || send.Reason != "Practice: nothing sent." {
		t.Fatalf("a practice send reads %s %q", send.State, send.Reason)
	}
	if score.Engineer == nil || score.Engineer.Resource != "ceap-dev-blockrun" || score.Engineer.Service != "lambda" || score.Engineer.Tables[0] != "ds_f__scores_r" ||
		score.Engineer.Record != "/data/f/recipes/r?block=score&run=p2" || score.Engineer.Output != "recipe-runs/p2/score.json" {
		t.Fatalf("score engineer %+v", score.Engineer)
	}
	if measure.Engineer.Resource != "ceap-dev-recipe" || measure.Engineer.Service != "glue" || stepOf(f, mr.BlockStore).Engineer.Resource != "ceap-dev-recipe-score" {
		t.Fatalf("a step without a recorded resource is guessed: %+v", stepOf(f, mr.BlockStore).Engineer)
	}
}

func TestAMeasureWithNoBaselineVerdictOpensTheFlowWithItsOwnResult(t *testing.T) {
	f := &Flow{Steps: []FlowStep{
		{Block: mr.BlockSend, State: StepSkippedInDry},
		{Block: mr.BlockMeasure, State: StepDoneState, Text: "Practice: how well it picks, nothing was sent. The picks reached the outcome 4 points more often."},
	}}
	v := resultVerdict(f, "Practice run of 1 Jan 2026")
	if v.Words != "Practice run of 1 Jan 2026: the picks reached the outcome 4 points more often." || v.Tone != ToneNeutral {
		t.Fatalf("%+v", v)
	}
}

func TestAnAcceptIsDoneOnlyWhenAModelWentLive(t *testing.T) {
	cases := map[string]struct {
		facts    map[string]string
		approval *mr.Approval
		want     string
	}{
		"kept":        {map[string]string{"decision": "kept"}, nil, StepSkippedInDry},
		"accepted":    {map[string]string{"decision": "accepted"}, nil, StepDoneState},
		"auto":        {map[string]string{"decision": "auto_promote"}, nil, StepDoneState},
		"old, person": {nil, &mr.Approval{}, StepDoneState},
		"old, nobody": {nil, nil, StepSkippedInDry},
	}
	old := FlowStep{State: StepDoneState}
	honestTick(&old, mr.BlockAccept, mr.BlockState{State: "passed", Sentence: "Model version 3 is the champion now: it passed again."}, &mr.Run{})
	if old.State != StepDoneState {
		t.Fatalf("an older record whose model went live reads %s", old.State)
	}
	for name, c := range cases {
		s := FlowStep{State: StepDoneState}
		honestTick(&s, mr.BlockAccept, mr.BlockState{State: "passed", Ran: &mr.Ran{Facts: c.facts}}, &mr.Run{Approval: c.approval})
		if s.State != c.want {
			t.Errorf("%s: %s, want %s", name, s.State, c.want)
		}
	}
	live := FlowStep{State: StepDoneState}
	honestTick(&live, mr.BlockSend, mr.BlockState{State: "passed", Out: 12, Ran: &mr.Ran{Facts: map[string]string{"practice": "false", "sent": "12"}}}, &mr.Run{})
	if live.State != StepDoneState {
		t.Fatalf("a send that sent 12 reads %s", live.State)
	}
}
