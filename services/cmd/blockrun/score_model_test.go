package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

type modelsFake struct {
	model mr.Model
	err   error
}

func (f modelsFake) GetModel(context.Context, string, int) (mr.Model, error) { return f.model, f.err }

func TestTheScorerIsPickedFromTheModelItemAndAReadErrorStopsTheRun(t *testing.T) {
	ctx := context.Background()
	if _, sm, err := sageMakerChampion(ctx, modelsFake{err: mr.ErrNotFound}, "r", 3); err != nil || sm {
		t.Fatalf("a version with no model item must keep today's scoring, got sagemaker=%v err=%v", sm, err)
	}
	if _, sm, err := sageMakerChampion(ctx, modelsFake{model: mr.Model{Made: mr.Made{Backend: mr.BackendGlue}}}, "r", 3); err != nil || sm {
		t.Fatalf("a Glue version must keep today's scoring, got sagemaker=%v err=%v", sm, err)
	}
	if _, sm, err := sageMakerChampion(ctx, modelsFake{model: mr.Model{Made: mr.Made{Backend: mr.BackendSageMaker}}}, "r", 3); err != nil || !sm {
		t.Fatalf("a SageMaker version must take the SageMaker scorer, got sagemaker=%v err=%v", sm, err)
	}
	boom := errors.New("ProvisionedThroughputExceededException")
	_, sm, err := sageMakerChampion(ctx, modelsFake{err: boom}, "busy-zones", 3)
	if sm || !errors.Is(err, boom) || !strings.Contains(err.Error(), "read model version 3 of recipe busy-zones to pick its scorer") {
		t.Fatalf("a store error must stop the run with a clear message, got sagemaker=%v err=%v", sm, err)
	}
}
