package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/gap"
)

type HTTPProxy func(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error)

type ScheduledRunner interface {
	StartScheduledRun(ctx context.Context, programID string) error
}

func RouteEvents(proxy HTTPProxy, runs ScheduledRunner) func(ctx context.Context, raw json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var scheduled gap.ScheduledRun
		if json.Unmarshal(raw, &scheduled) == nil && scheduled.ScheduledRun != "" {
			return nil, runs.StartScheduledRun(ctx, scheduled.ScheduledRun)
		}
		var req events.APIGatewayV2HTTPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("decode the api event: %w", err)
		}
		return proxy(ctx, req)
	}
}
