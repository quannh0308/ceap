package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/app"
)

func TestRouteEventSendsScheduledRunsToTheConnector(t *testing.T) {
	var got app.ScheduledRun
	runner := func(_ context.Context, ev app.ScheduledRun, _ time.Time) (app.ConnectorRun, bool, error) {
		got = ev
		return app.ConnectorRun{RunID: "run-1", Status: app.RunUploaded}, true, nil
	}
	proxy := func(context.Context, events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
		t.Fatal("a scheduled run must not reach the HTTP handler")
		return events.APIGatewayV2HTTPResponse{}, nil
	}
	out, err := routeEvent(proxy, runner, time.Now)(context.Background(), json.RawMessage(`{"connector":{"appId":"csv-url-connector","datasetId":"online_retail"}}`))
	run, ok := out.(app.ConnectorRun)
	if err != nil || !ok || run.RunID != "run-1" || got.DatasetID != "online_retail" {
		t.Fatalf("out %+v err %v got %+v", out, err, got)
	}
}

func TestRouteEventSendsHTTPToTheProxy(t *testing.T) {
	runner := func(context.Context, app.ScheduledRun, time.Time) (app.ConnectorRun, bool, error) {
		return app.ConnectorRun{}, false, errors.New("must not run")
	}
	proxy := func(_ context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
		return events.APIGatewayV2HTTPResponse{StatusCode: 200, Body: req.RawPath}, nil
	}
	route := routeEvent(proxy, runner, time.Now)
	out, err := route(context.Background(), json.RawMessage(`{"rawPath":"/health","requestContext":{"http":{"method":"GET"}}}`))
	resp, ok := out.(events.APIGatewayV2HTTPResponse)
	if err != nil || !ok || resp.Body != "/health" {
		t.Fatalf("out %+v err %v", out, err)
	}
	if _, err := route(context.Background(), json.RawMessage(`[1]`)); err == nil {
		t.Fatal("want an error for an event that is neither")
	}
}
