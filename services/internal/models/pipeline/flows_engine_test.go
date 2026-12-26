package pipeline

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func trainRun(id string) *modelrecipe.Run {
	glue := &modelrecipe.Ran{Kind: "glue", Resource: "ceap-dev-recipe-blocks"}
	blocks := map[string]modelrecipe.BlockState{}
	for _, b := range modelrecipe.Flows[modelrecipe.FlowTrain] {
		blocks[b] = modelrecipe.BlockState{State: modelrecipe.RunPassed, Ran: glue}
	}
	return &modelrecipe.Run{RunID: id, Flow: modelrecipe.FlowTrain, Blocks: blocks}
}

func trainStep(d *Diagram) DiagramNode {
	for _, n := range d.Nodes {
		if n.ID == "step:"+modelrecipe.BlockTrain {
			return n
		}
	}
	return DiagramNode{}
}

func TestTheTrainStepIsDrawnOnTheBackendItsRunTrainedOn(t *testing.T) {
	blocks := modelrecipe.Flows[modelrecipe.FlowTrain]
	f := &Flow{Steps: make([]FlowStep, len(blocks))}
	for _, c := range []struct {
		name    string
		trained Trained
		service string
		job     string
	}{
		{"sagemaker run", Trained{RunID: "r1", Backend: modelrecipe.BackendSageMaker, Job: "s51-fit-7"}, "sagemaker", "compute:sagemaker:s51-fit-7"},
		{"glue run", Trained{RunID: "r1", Backend: modelrecipe.BackendGlue}, "glue", "compute:glue:ceap-dev-recipe-blocks"},
		{"no model record", Trained{}, "glue", "compute:glue:ceap-dev-recipe-blocks"},
		{"another run's record", Trained{RunID: "r0", Backend: modelrecipe.BackendSageMaker}, "glue", "compute:glue:ceap-dev-recipe-blocks"},
	} {
		d := diagramOf(f, "recipe-train", blocks, trainRun("r1"), c.trained)
		if n := trainStep(d); n.Service != c.service {
			t.Errorf("%s: train step on %q, want %q", c.name, n.Service, c.service)
		}
		found := false
		for _, e := range d.Edges {
			found = found || e.From == c.job && e.To == "step:"+modelrecipe.BlockTrain && e.Verb == EdgeRuns
		}
		if !found {
			t.Errorf("%s: no %s runs the train step", c.name, c.job)
		}
		data := d.Nodes[0]
		if data.Service != "glue" {
			t.Errorf("%s: the data step moved off its own job: %q", c.name, data.Service)
		}
	}
}

func TestTheTrainStepEngineerLineNamesTheBackendThatTrained(t *testing.T) {
	run := trainRun("r2")
	s := &FlowStep{Engineer: &StepEngineer{Service: BindSFN, Resource: "ceap-dev-recipe-train"}}
	rf := &RecipeFlow{Trained: Trained{RunID: "r2", Backend: modelrecipe.BackendSageMaker}}
	recordStep(s, modelrecipe.BlockTrain, run.Blocks[modelrecipe.BlockTrain], run, rf, stepLinks{"fam", "rec"})
	if s.Engineer.Service != "sagemaker" || s.Engineer.Resource != "sagemaker training job" {
		t.Errorf("engineer line: %+v", s.Engineer)
	}
}
