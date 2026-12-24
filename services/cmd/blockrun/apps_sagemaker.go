package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// runAppSageMaker fits an app's own SageMaker training job as a candidate. Lane A builds it.
func runAppSageMaker(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, notBuilt("an app's SageMaker training job")
}
