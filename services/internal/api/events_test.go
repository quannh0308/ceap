package api

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/aws/aws-lambda-go/events"
)

type fakeScheduledRuns struct{ started []string }

func (f *fakeScheduledRuns) StartScheduledRun(_ context.Context, id string) error {
	f.started = append(f.started, id)
	return nil
}

func TestRouteEventsStartsAScheduledRunOrServesHTTP(t *testing.T) {
	runs, paths := &fakeScheduledRuns{}, []string{}
	proxy := func(_ context.Context, req events.APIGatewayV2HTTPRequest) (events.APIGatewayV2HTTPResponse, error) {
		paths = append(paths, req.RawPath)
		return events.APIGatewayV2HTTPResponse{StatusCode: 200}, nil
	}
	route := RouteEvents(proxy, runs)
	if _, err := route(context.Background(), json.RawMessage(`{"scheduledRun":"win-back"}`)); err != nil {
		t.Fatal(err)
	}
	out, err := route(context.Background(), json.RawMessage(`{"rawPath":"/health","requestContext":{"http":{"method":"GET"}}}`))
	if err != nil || out.(events.APIGatewayV2HTTPResponse).StatusCode != 200 {
		t.Fatalf("out %v err %v", out, err)
	}
	if len(runs.started) != 1 || runs.started[0] != "win-back" || len(paths) != 1 || paths[0] != "/health" {
		t.Fatalf("started %v paths %v", runs.started, paths)
	}
	if _, err := route(context.Background(), json.RawMessage(`[1]`)); err == nil {
		t.Fatal("want an error for an unknown event")
	}
}
