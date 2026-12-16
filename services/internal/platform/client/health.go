package client

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

var ErrUnexpectedStatus = errors.New("unexpected status")

func FetchHealth(ctx context.Context, doer gen.HttpRequestDoer, apiURL, idToken string) (gen.Health, error) {
	c, err := gen.NewClientWithResponses(apiURL, gen.WithHTTPClient(doer), gen.WithRequestEditorFn(addBearer(idToken)))
	if err != nil {
		return gen.Health{}, fmt.Errorf("fetch health: %w", err)
	}
	resp, err := c.GetHealthWithResponse(ctx)
	if err != nil {
		return gen.Health{}, fmt.Errorf("fetch health: %w", err)
	}
	if resp.JSON200 == nil {
		return gen.Health{}, fmt.Errorf("fetch health: %w %d", ErrUnexpectedStatus, resp.StatusCode())
	}
	return *resp.JSON200, nil
}

func addBearer(token string) gen.RequestEditorFn {
	return func(_ context.Context, req *http.Request) error {
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		return nil
	}
}
