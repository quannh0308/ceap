package client

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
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
	resp, err := a.client.GetRunWithResponse(ctx, id, nil)
	if err != nil {
		return gen.Run{}, fmt.Errorf("fetch run %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		return gen.Run{}, fmt.Errorf("fetch run %s: %w", id, pickError(resp.StatusCode(), resp.JSON404))
	}
	return *resp.JSON200, nil
}

func (a *API) StartRun(ctx context.Context, id string, req gen.PreviewRequest) (gen.RunAccepted, error) {
	resp, err := a.client.PostProgramRunWithResponse(ctx, id, req)
	if err != nil {
		return gen.RunAccepted{}, fmt.Errorf("start live run of %s: %w", id, err)
	}
	if resp.JSON201 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON409)
		return gen.RunAccepted{}, fmt.Errorf("start live run of %s: %w", id, failure)
	}
	return *resp.JSON201, nil
}

func (a *API) ApproveRun(ctx context.Context, runID, decision string) (gen.RunApproval, error) {
	resp, err := a.client.PostRunApprovalWithResponse(ctx, runID, gen.RunDecision{Decision: (*gen.RunDecisionDecision)(&decision)})
	if err != nil {
		return gen.RunApproval{}, fmt.Errorf("approve run %s: %w", runID, err)
	}
	if resp.JSON200 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON403, resp.JSON404, resp.JSON409)
		return gen.RunApproval{}, fmt.Errorf("%s run %s: %w", decision, runID, failure)
	}
	return *resp.JSON200, nil
}
