package main

import (
	"context"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// scoreSageMaker scores a SageMaker-trained version in batch. Lane V builds it.
func scoreSageMaker(_ context.Context, _ *runner.BlockInput, m mr.Model) (scored, error) {
	return scored{}, notBuilt("batch scoring of a SageMaker " + m.Learner + " version")
}

// runTransform runs one SageMaker Batch Transform. Lane V builds it.
func runTransform(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, notBuilt("SageMaker Batch Transform")
}
