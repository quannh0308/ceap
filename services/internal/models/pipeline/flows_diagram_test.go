package pipeline

import (
	"context"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/touch"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func nodeNamed(d *Diagram, id string) *DiagramNode {
	for i := range d.Nodes {
		if d.Nodes[i].ID == id {
			return &d.Nodes[i]
		}
	}
	return nil
}

func TestADiagramDrawsOnlyWhatTheRunRecordNames(t *testing.T) {
	ended := flowNow.Add(-time.Minute)
	fn := &mr.Ran{Kind: "lambda", Resource: "ceap-dev-blockrun"}
	withTouches := func(ts ...touch.Touch) *mr.Ran { r := *fn; r.Touches = ts; return &r }
	run := mr.Run{Flow: mr.FlowScore, RunID: "r1", State: mr.RunPassed, StartedAt: flowNow.Add(-time.Hour), EndedAt: &ended, Input: mr.FlowInput{Mode: mr.ModePractice},
		Blocks: map[string]mr.BlockState{
			mr.BlockScore: {State: "passed", Out: 10, Sentence: "Scored 10.", Ran: withTouches(touch.Touch{Service: "Athena", Resource: "ds_shop_forecast"},
				touch.Touch{Service: "S3", Resource: "art", Write: true, Detail: "executions/"})},
			mr.BlockStore:   {State: "passed", Out: 10, Sentence: "Stored 10.", Ran: withTouches(touch.Touch{Service: "S3", Resource: "art", Write: true, Detail: "executions/"})},
			mr.BlockMonitor: {State: "passed", Sentence: "Watched."},
			mr.BlockFilter:  {State: "passed", In: 10, Out: 9, Sentence: "Kept 9.", Ran: withTouches(touch.Touch{Service: "DynamoDB", Resource: "ceap-dev"})},
		}}
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "f"}, Now: flowNow, Engineer: true, Recipes: []RecipeFlow{{ID: "r", Title: "R", Units: "orders", Runs: []mr.Run{run}}}}
	f := recipeFlowNamed(ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in), "recipe-score:r")
	if f.Steps[6].Group != GroupSend || f.Steps[6].Block != mr.BlockSend {
		t.Fatalf("a step the run never reached keeps its stage: %+v", f.Steps[6])
	}
	checkDrawnDiagram(t, f.Diagram)
}

func checkDrawnDiagram(t *testing.T, d *Diagram) {
	t.Helper()
	if d == nil || d.Machine != "ceap-dev-recipe-score" || d.MachineState != NodeInUse {
		t.Fatalf("%+v", d)
	}
	fnNode := nodeNamed(d, "compute:lambda:ceap-dev-blockrun")
	if fnNode == nil || fnNode.State != NodeInUse || nodeNamed(d, "data:athena:ds_shop_forecast") == nil || nodeNamed(d, "data:ddb:ceap-dev") == nil {
		t.Fatalf("nodes %+v", d.Nodes)
	}
	runs := 0
	for _, e := range d.Edges {
		if e.From == fnNode.ID && e.Verb == EdgeRuns {
			runs++
		}
	}
	if runs != 3 {
		t.Fatalf("one function runs %d steps, want 3", runs)
	}
	if n := nodeNamed(d, "step:monitor"); n == nil || n.State != NodeProposed {
		t.Fatalf("a step with no recorded resource is drawn %+v", n)
	}
	if n := nodeNamed(d, "step:send"); n == nil || n.State != NodeProposed {
		t.Fatalf("a step that never ran is drawn %+v", n)
	}
	if len(d.Nodes) != 8+1+3 {
		t.Fatalf("one node per step, function and resource: %d", len(d.Nodes))
	}
}

func TestACustomerViewFlowHasNoDiagram(t *testing.T) {
	in := &FlowInput{Stage: "dev", Family: home.Family{ID: "f"}, Now: flowNow, Recipes: []RecipeFlow{{ID: "r", Title: "R", Draft: true}}}
	flows := ReadFlows(context.Background(), &fakeLive{states: liveStates()}, in)
	for _, f := range append(flows.Live, flows.Proposed...) {
		if f.Diagram != nil {
			t.Fatalf("%s has a diagram without the engineer right", f.ID)
		}
	}
}
