package client

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func (a *API) FetchModel(ctx context.Context, name string) (gen.Model, error) {
	resp, err := a.client.GetModelWithResponse(ctx, name)
	if err != nil {
		return gen.Model{}, fmt.Errorf("fetch model %s: %w", name, err)
	}
	if resp.JSON200 == nil {
		return gen.Model{}, fmt.Errorf("fetch model %s: %w", name, pickError(resp.StatusCode(), resp.JSON404))
	}
	return *resp.JSON200, nil
}

func (a *API) StartTraining(ctx context.Context, name string) (string, error) {
	resp, err := a.client.PostModelTrainingWithResponse(ctx, name)
	if err != nil {
		return "", fmt.Errorf("train model %s: %w", name, err)
	}
	if resp.JSON202 == nil {
		return "", fmt.Errorf("train model %s: %w", name, pickError(resp.StatusCode(), resp.JSON404, resp.JSON409))
	}
	return resp.JSON202.ExecutionId, nil
}

func (a *API) FetchCandidates(ctx context.Context, programID string) (gen.CandidateBoard, error) {
	resp, err := a.client.ListProgramCandidatesWithResponse(ctx, programID)
	if err != nil {
		return gen.CandidateBoard{}, fmt.Errorf("fetch candidates of %s: %w", programID, err)
	}
	if resp.JSON200 == nil {
		return gen.CandidateBoard{}, fmt.Errorf("fetch candidates of %s: %w", programID, pickError(resp.StatusCode(), resp.JSON404))
	}
	return *resp.JSON200, nil
}
