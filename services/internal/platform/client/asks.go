package client

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func (a *API) ConnectAsk(ctx context.Context, programID string, req gen.ExecutorConfigRequest) (gen.ExecutorConfig, error) {
	resp, err := a.client.PutProgramActionsWithResponse(ctx, programID, req)
	if err != nil {
		return gen.ExecutorConfig{}, fmt.Errorf("connect ask of %s: %w", programID, err)
	}
	if resp.JSON200 == nil {
		return gen.ExecutorConfig{}, fmt.Errorf("connect ask of %s: %w", programID, pickError(resp.StatusCode(), resp.JSON400, resp.JSON404))
	}
	return *resp.JSON200, nil
}

func (a *API) PostResult(ctx context.Context, req gen.ResultSubmission) (gen.ResultCaptured, error) {
	resp, err := a.client.PostResultsWithResponse(ctx, req)
	if err != nil {
		return gen.ResultCaptured{}, fmt.Errorf("post result: %w", err)
	}
	if resp.JSON201 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON401, resp.JSON409, resp.JSON410)
		return gen.ResultCaptured{}, fmt.Errorf("post result: %w", failure)
	}
	return *resp.JSON201, nil
}
