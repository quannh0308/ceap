package client

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func (a *API) FetchReadout(ctx context.Context, id string, params gen.GetProgramReadoutParams) (gen.Readout, []byte, error) {
	resp, err := a.client.GetProgramReadoutWithResponse(ctx, id, &params)
	if err != nil {
		return gen.Readout{}, nil, fmt.Errorf("fetch the readout of %s: %w", id, err)
	}
	if resp.JSON200 == nil {
		failure := pickError(resp.StatusCode(), resp.JSON400, resp.JSON404, resp.JSON503)
		return gen.Readout{}, nil, fmt.Errorf("fetch the readout of %s: %w", id, failure)
	}
	return *resp.JSON200, resp.Body, nil
}
