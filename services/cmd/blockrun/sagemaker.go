package main

import (
	"context"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// sageMakerCandidate builds the CreateTrainingJob request, slot pool and estimate of one candidate. Lane S builds it.
func sageMakerCandidate(_ *runner.BlockInput, c mr.Candidate, _ runner.CandidateTask, _ float64) (runner.CandidateTask, error) {
	return runner.CandidateTask{}, notBuilt("SageMaker training of " + c.Learner)
}

// takeSageMakerSlot leases one account-wide SageMaker slot of the candidate's pool. Lane S builds it.
func takeSageMakerSlot(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, notBuilt("the SageMaker slot count")
}

// releaseSageMakerSlot ends the candidate's slot lease. Lane S builds it.
func releaseSageMakerSlot(_ context.Context, _ *runner.TaskInput) (map[string]any, error) {
	return nil, notBuilt("the SageMaker slot count")
}

// exportPlan is the gate and arguments of the Glue run that exports a SageMaker candidate's windows. Lane S builds it.
func exportPlan(_ *runner.BlockInput) (gate *runner.Gate, args map[string]string) {
	return nil, nil
}
