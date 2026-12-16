package client

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func (a *API) ScoreRecord(ctx context.Context, programID string, r gen.ScoreRequest) (gen.OnlineScore, error) {
	resp, err := a.client.PostProgramScoreWithResponse(ctx, programID, r)
	if err != nil {
		return gen.OnlineScore{}, fmt.Errorf("score a record of %s: %w", programID, err)
	}
	if resp.JSON200 == nil {
		return gen.OnlineScore{}, fmt.Errorf("score a record of %s: %w", programID, pickError(resp.StatusCode(), resp.JSON400, resp.JSON401, resp.JSON404))
	}
	return *resp.JSON200, nil
}
