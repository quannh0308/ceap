package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/app"
)

type proxyFunc func(ctx context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error)

type connectorRunner func(ctx context.Context, ev app.ScheduledRun, now time.Time) (app.ConnectorRun, bool, error)

func routeEvent(proxy proxyFunc, runConnector connectorRunner, now func() time.Time) func(context.Context, json.RawMessage) (any, error) {
	return func(ctx context.Context, raw json.RawMessage) (any, error) {
		var scheduled app.ScheduleEvent
		if err := json.Unmarshal(raw, &scheduled); err == nil && scheduled.Connector != nil {
			run, ran, err := runConnector(ctx, *scheduled.Connector, now())
			slog.InfoContext(ctx, "scheduled connector run", "app", scheduled.Connector.AppID, "dataset", scheduled.Connector.DatasetID,
				"ran", ran, "runId", run.RunID, "status", run.Status, "reason", run.Reason, "error", err)
			return run, err
		}
		var req events.APIGatewayV2HTTPRequest
		if err := json.Unmarshal(raw, &req); err != nil {
			return nil, fmt.Errorf("decode api event: %w", err)
		}
		return proxy(ctx, req)
	}
}
