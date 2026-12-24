package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// runAppEndpoint scores through an app's own SageMaker endpoint. Lane A builds it.
func runAppEndpoint(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, notBuilt("an app's SageMaker endpoint")
}
