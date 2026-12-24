package api

import (
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func viewFlow(fixed bool) gen.Flow {
	text := func(s string) *string { return &s }
	n := func(v int64) *int64 { return &v }
	block := func(s string) *string { return &s }
	f := gen.Flow{Kind: "recipe-score", Title: "Slow orders: pick targets", LastRun: &gen.FlowRun{Result: "succeeded", At: time.Now()},
		Triggers: []gen.FlowTrigger{{Words: "Only when you start it", Enabled: false}, {Words: "When you press Run", Enabled: true}},
		Steps: []gen.FlowStep{
			{Name: "Score each order", State: gen.FlowStepStateDone, Text: text("Read the forecast model 2 made at the practice origin 2 Jun 2016.")},
			{Name: "Drop who may not be asked", State: gen.FlowStepStateDone, Text: text("Kept 9 of 10; set aside 1 that fail the rule big orders.")},
			{Name: "Send the list", State: gen.FlowStepStateDone, Text: text("Practice: nothing was sent.")},
		}}
	f.Steps[0].Engineer = &gen.FlowStepEngineer{Resource: "ceap-dev-recipe-score"}
	f.Steps[1].Engineer = &gen.FlowStepEngineer{Resource: "ceap-dev-recipe-score"}
	f.Steps[2].Engineer = &gen.FlowStepEngineer{Resource: "ceap-dev-recipe-score"}
	if !fixed {
		return f
	}
	f.Triggers = f.Triggers[1:]
	f.Verdict = &gen.FlowVerdict{Words: "Practice run: worse than the baseline.", Tone: gen.FlowVerdictToneBad}
	f.Model = &gen.FlowModel{Name: "model version 2", Link: "/x"}
	f.History = &[]gen.FlowHistoryRun{{RunId: "r", Words: "practice, done"}}
	f.Steps[0].Text, f.Steps[0].Block, f.Steps[0].RowsIn, f.Steps[0].RowsOut = text("Read the forecast that model version 2 made on the practice day 2 Jun 2016."), block("score"), n(20), n(10)
	f.Steps[1].Text, f.Steps[1].Rejected = text(`Kept 9 of 10; set aside 1 that break the rule "items is at least 2".`), n(1)
	f.Steps[1].Reasons = &[]gen.FlowReason{{Key: "rule:big", Words: "x", Count: 1}}
	f.Steps[2].State, f.Steps[2].Text = gen.FlowStepStateSkipped, text("Practice: nothing sent.")
	rec := "/r"
	for i := range f.Steps {
		f.Steps[i].Engineer = &gen.FlowStepEngineer{Resource: []string{"ceap-dev-blockrun", "ceap-dev-blockrun", "ceap-dev-recipe"}[i], Record: &rec}
	}
	return f
}

func TestTheDiagramCheckFlagsAnUnrecordedStepAndANodeNoRecordNames(t *testing.T) {
	zero, one := 0, 1
	lambda, unrec := "lambda", "ran, not recorded"
	f := gen.Flow{Kind: "recipe-score", Title: "T", LastRun: &gen.FlowRun{Result: "succeeded"},
		Steps: []gen.FlowStep{{Name: "Score", State: gen.FlowStepStateDone, Engineer: &gen.FlowStepEngineer{Resource: "fn"}}, {Name: "Store", State: gen.FlowStepStateDone}},
		Diagram: &gen.FlowDiagram{MachineState: gen.FlowDiagramMachineStateInUse, Nodes: []gen.FlowDiagramNode{
			{Id: "step:score", Role: gen.FlowDiagramNodeRoleStep, Name: "Score", State: gen.FlowDiagramNodeStateInUse, Step: &zero},
			{Id: "step:store", Role: gen.FlowDiagramNodeRoleStep, Name: "Store", State: gen.FlowDiagramNodeStateProposed, Step: &one, Detail: &unrec},
			{Id: "compute:lambda:fn", Role: gen.FlowDiagramNodeRoleCompute, Service: &lambda, Name: "fn", State: gen.FlowDiagramNodeStateInUse},
			{Id: "data:s3:stray", Role: gen.FlowDiagramNodeRoleData, Name: "stray", State: gen.FlowDiagramNodeStateInUse},
		}, Edges: []gen.FlowDiagramEdge{{From: "compute:lambda:fn", To: "step:score", Verb: gen.Runs}}}}
	hits := strings.Join(diagramHits(&f), "\\n")
	if !strings.Contains(hits, `step "Store"`) || !strings.Contains(hits, `"stray", which no step's record names`) || strings.Contains(hits, `"fn"`) {
		t.Fatalf("%s", hits)
	}
	f.Diagram.Nodes[1].State, f.Diagram.Nodes = gen.FlowDiagramNodeStateInUse, f.Diagram.Nodes[:3]
	if h := diagramHits(&f); len(h) != 0 {
		t.Fatalf("a diagram drawn from its record still hits: %v", h)
	}
	f.Diagram = nil
	if h := diagramHits(&f); len(h) != 1 {
		t.Fatalf("a flow that ran with no diagram: %v", h)
	}
}

func TestTheFlowViewCheckFindsEachClassAndClearsOnceFixed(t *testing.T) {
	broken := viewFlow(false)
	hits := strings.Join(append(flowViewHits(&broken), engineerViewHits(&broken)...), "\n")
	for _, want := range []string{"no verdict", "does not name it", "no run history", `"model 2"`, `"practice origin"`, `"fail the rule big orders"`,
		`ticks "Send the list" as done`, "funnel is not drawn", `"Only when you start it"`, "on every step"} {
		if !strings.Contains(hits, want) {
			t.Errorf("missing %q in\n%s", want, hits)
		}
	}
	fixed := viewFlow(true)
	if h := append(flowViewHits(&fixed), engineerViewHits(&fixed)...); len(h) != 0 {
		t.Fatalf("a fixed flow still hits: %v", h)
	}
}
