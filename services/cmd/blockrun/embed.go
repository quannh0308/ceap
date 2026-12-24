package main

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// runEmbed embeds the text, image and video values of a run's export. Lane E builds it.
func runEmbed(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, notBuilt("embedding")
}
