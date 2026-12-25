package runner

import (
	"context"
	"math"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func TestATrainBlockWithCandidatesPreparesTheMapThePreflightAndTheJudgeStep(t *testing.T) {
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	h := g.r.Handlers[mr.BlockTrain]
	h.Kind, h.Job, h.USD, h.Minutes = KindGlue, "ceap-dev-recipe", 0.5, 30
	h.Candidates = func(context.Context, *BlockInput) (Plan, error) {
		return Plan{Candidates: []CandidateTask{
			{ID: "a", Task: "fixture_train", GateKind: "sagemaker", USD: 0.23, Minutes: 60},
			{ID: "b", Task: "sagemaker_train", GateKind: "sagemaker", USD: 1.41, Minutes: 90},
		}, JudgeArgs: map[string]string{"--entry": "judge"}}, nil
	}
	g.r.Handlers[mr.BlockTrain] = h
	in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowTrain, RunID: "r-c", Trigger: mr.TriggerManual, RecipeVersion: 1}
	prep, err := g.r.Handle(context.Background(), Request{Op: OpPrepare, Input: in, Block: mr.BlockTrain, Carry: map[string]string{mr.BlockTarget: "k"}})
	if err == nil {
		t.Fatalf("the train block reads its target output first, got %+v", prep)
	}
	key := OutputKey("r-c", mr.BlockTarget)
	g.objects.Objects[key] = `{"contract":"target/1","block":"target","state":"passed","data":{}}`
	prep, err = g.r.Handle(context.Background(), Request{Op: OpPrepare, Input: in, Block: mr.BlockTrain, Carry: map[string]string{mr.BlockTarget: key}})
	if err != nil {
		t.Fatal(err)
	}
	if prep.Kind != KindCandidates || len(prep.Candidates) != 2 || prep.Preflight == nil || prep.Preflight.USD != 0.23+1.41 || prep.Preflight.Minutes != 90 {
		t.Fatalf("want two Map items and a preflight of their sum, got %+v", prep)
	}
	if prep.Gate == nil || prep.Gate.USD != 0.5 || prep.Job != "ceap-dev-recipe" || prep.Args["--entry"] != "judge" || prep.Args["--block"] != mr.BlockTrain {
		t.Fatalf("want the judge step as a gated Glue run of the train block, got gate %+v job %q args %v", prep.Gate, prep.Job, prep.Args)
	}
}

func TestATrainBlockWithNoCandidatesRunsTodaysGlueFlow(t *testing.T) {
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	h := g.r.Handlers[mr.BlockTrain]
	h.Kind, h.Job, h.USD, h.Minutes = KindGlue, "ceap-dev-recipe", 0.5, 30
	h.Candidates = func(context.Context, *BlockInput) (Plan, error) { return Plan{}, nil }
	g.r.Handlers[mr.BlockTrain] = h
	key := OutputKey("r-g", mr.BlockTarget)
	g.objects.Objects[key] = `{"contract":"target/1","block":"target","state":"passed","data":{}}`
	in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowTrain, RunID: "r-g", Trigger: mr.TriggerManual, RecipeVersion: 1}
	prep, err := g.r.Handle(context.Background(), Request{Op: OpPrepare, Input: in, Block: mr.BlockTrain, Carry: map[string]string{mr.BlockTarget: key}})
	if err != nil || prep.Kind != KindGlue || prep.Candidates != nil || prep.Preflight != nil || prep.Args["--entry"] != "" {
		t.Fatalf("want today's Glue train block unchanged, got %+v %v", prep, err)
	}
}

func TestATaskOpRunsItsTaskAndRefusesAnUnknownOne(t *testing.T) {
	g := newRig(t)
	g.r.Tasks = map[string]TaskFunc{"fixture_train": func(ctx context.Context, in *TaskInput) (map[string]any, error) {
		return map[string]any{"id": in.Candidate.ID, "status": "fit"}, in.Write(ctx, "executions/r/candidates/a/fit.json", []byte(`{}`))
	}}
	res, err := g.r.Handle(context.Background(), Request{Op: OpTask, Task: "fixture_train", Candidate: &CandidateTask{ID: "a"}})
	if err != nil || res.Result["id"] != "a" || g.objects.Objects["executions/r/candidates/a/fit.json"] != "{}" {
		t.Fatalf("want the fit recorded, got %+v %v", res, err)
	}
	if _, err := g.r.Handle(context.Background(), Request{Op: OpTask, Task: "nothing"}); err == nil || !strings.Contains(err.Error(), "no code runs") {
		t.Fatalf("an unknown task is refused, got %v", err)
	}
}

func TestAnExportInThePlanIsAGatedGlueRunOfTheSameJobCountedInThePreflight(t *testing.T) {
	g := newRig(t)
	rec := loadFixture(t, "retail-repeat-buyers")
	g.live(t, rec)
	h := g.r.Handlers[mr.BlockTrain]
	h.Kind, h.Job, h.USD, h.Minutes = KindGlue, "ceap-dev-recipe", 0.5, 30
	h.Candidates = func(context.Context, *BlockInput) (Plan, error) {
		return Plan{Candidates: []CandidateTask{{ID: "b", Task: "sagemaker_train", GateKind: "sagemaker", USD: 1.41, Minutes: 90}},
			JudgeArgs: map[string]string{"--entry": "judge"},
			Export:    &Gate{USD: 0.2, Minutes: 60, Step: "recipe train export"}, ExportArgs: map[string]string{"--entry": "export"}}, nil
	}
	g.r.Handlers[mr.BlockTrain] = h
	key := OutputKey("r-e", mr.BlockTarget)
	g.objects.Objects[key] = `{"contract":"target/1","block":"target","state":"passed","data":{}}`
	in := mr.FlowInput{RecipeID: rec.RecipeID, Flow: mr.FlowTrain, RunID: "r-e", Trigger: mr.TriggerManual, RecipeVersion: 1}
	prep, err := g.r.Handle(context.Background(), Request{Op: OpPrepare, Input: in, Block: mr.BlockTrain, Carry: map[string]string{mr.BlockTarget: key}})
	if err != nil || prep.Export == nil || prep.Export.Gate.Step != "recipe train export" || prep.Export.Args["--entry"] != "export" || prep.Export.Args["--block"] != mr.BlockTrain ||
		prep.Export.Args["--output_key"] != "executions/r-e/train/export.json" {
		t.Fatalf("want the export as a gated run of the train block with its own entry, got %+v %v", prep.Export, err)
	}
	if prep.Args["--entry"] != "judge" || math.Abs(prep.Preflight.USD-1.61) > 1e-9 {
		t.Fatalf("the judge keeps its entry and the preflight counts the export, got %v %+v", prep.Args, prep.Preflight)
	}
}
