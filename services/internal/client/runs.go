package client

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/client/gen"
)

func (a *API) StartPreview(ctx context.Context, id string, req gen.PreviewRequest) (gen.RunAccepted, error) {
	resp, err := a.client.PostProgramPreviewWithResponse(ctx, id, req)
	if err != nil {
		return gen.RunAccepted{}, fmt.Errorf("start preview of %s: %w", id, err)
	}
	if resp.JSON202 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON409)
		return gen.RunAccepted{}, fmt.Errorf("start preview of %s: %w", id, failure)
	}
	return *resp.JSON202, nil
}

func (a *API) FetchRun(ctx context.Context, id string) (gen.Run, error) {
	resp, err := a.client.GetRunWithResponse(ctx, id)
	if err != nil {
		return gen.Run{}, fmt.Errorf("fetch run %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		return gen.Run{}, fmt.Errorf("fetch run %s: %w", id, pickError(resp.StatusCode(), resp.JSON404))
	}
	return *resp.JSON200, nil
}
