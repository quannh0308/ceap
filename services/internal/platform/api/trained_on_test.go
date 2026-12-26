package api

import (
	"context"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

func trainRunWith(id string, at time.Time, ran *mr.Ran) mr.Run {
	return mr.Run{Flow: mr.FlowTrain, RunID: id, State: mr.RunPassed, StartedAt: at, Input: mr.FlowInput{Flow: mr.FlowTrain, RunID: id, Mode: mr.ModeRun},
		Blocks: map[string]mr.BlockState{mr.BlockTrain: {State: mr.RunPassed, Ran: ran}}}
}

func TestARunThatKeptNoModelIsDrawnOnTheBackendItsCandidatesRanOn(t *testing.T) {
	g := newRecipeRig()
	d := g.s.deps.Recipes
	now := time.Date(2026, 12, 26, 9, 0, 0, 0, time.UTC)
	glue := &mr.Ran{Kind: "glue", Resource: "ceap-dev-recipe"}
	for _, c := range []struct {
		name string
		ran  *mr.Ran
		want pipeline.Trained
	}{
		{"sagemaker candidates", &mr.Ran{Kind: "glue", Backends: []string{mr.BackendSageMaker}, Jobs: []string{"ceap-dev-r-1-xgboost-sagemaker"}},
			pipeline.Trained{RunID: "r-new", Backend: mr.BackendSageMaker, Job: "ceap-dev-r-1-xgboost-sagemaker"}},
		{"two sagemaker jobs", &mr.Ran{Backends: []string{mr.BackendSageMaker}, Jobs: []string{"a", "b"}}, pipeline.Trained{RunID: "r-new", Backend: mr.BackendSageMaker}},
		{"candidates on two backends", &mr.Ran{Backends: []string{mr.BackendGlue, mr.BackendSageMaker}}, pipeline.Trained{}},
		{"a record from before candidates were kept", glue, pipeline.Trained{}},
	} {
		runs := []mr.Run{trainRunWith("r-old", now.Add(-time.Hour), &mr.Ran{Backends: []string{mr.BackendGlue}}), trainRunWith("r-new", now, c.ran)}
		if got := trainedOn(context.Background(), d, "shop-repeat", runs); got != c.want {
			t.Errorf("%s: %+v, want %+v", c.name, got, c.want)
		}
	}
}
