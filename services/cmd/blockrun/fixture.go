package main

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/prices"
)

const (
	fixtureInstance = "ml.m5.xlarge"
	statusFit       = "fit"
)

// fixtureUSD is a fixture candidate's estimate: what the same job would reserve on the smallest training instance.
func fixtureUSD(hours float64) float64 { return prices.SageMakerUSD(fixtureInstance, 1, hours) }

func fixtureKey(runID, candidate string) string {
	return fmt.Sprintf("executions/%s/candidates/%s/fit.json", runID, candidate)
}

// runFixtureTrain stands in for a SageMaker fit on a test stage: it starts no job, spends nothing and records the fit.
func runFixtureTrain(ctx context.Context, req *runner.TaskInput) (map[string]any, error) {
	if !fixtureTasks() {
		return nil, permanent("the fixture task runs only on a stage that turns fixture tasks on")
	}
	c := req.Candidate
	if c == nil {
		return nil, permanent("the fixture task got no candidate")
	}
	out := map[string]any{"id": c.ID, "learner": c.Learner, "backend": c.Backend, "status": statusFit, "billableS": 0, "costUsd": 0.0,
		"resultKey": fixtureKey(req.Input.RunID, c.ID), "task": TaskFixtureTrain}
	raw, err := json.Marshal(out)
	if err != nil {
		return nil, err
	}
	return out, req.Write(ctx, fixtureKey(req.Input.RunID, c.ID), raw)
}
