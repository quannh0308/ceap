package client

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func (a *API) CheckPayment(ctx context.Context, programID string, p gen.Payment) (gen.CheckDecision, error) {
	resp, err := a.client.PostProgramCheckWithResponse(ctx, programID, p)
	if err != nil {
		return gen.CheckDecision{}, fmt.Errorf("check a payment of %s: %w", programID, err)
	}
	if resp.JSON200 == nil {
		return gen.CheckDecision{}, fmt.Errorf("check a payment of %s: %w", programID, pickError(resp.StatusCode(), resp.JSON400, resp.JSON401, resp.JSON404))
	}
	return *resp.JSON200, nil
}
