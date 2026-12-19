package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

type fakeScheduledRuns struct {
	started, files, mined, refreshed, briefs, asked []string
	understood                                      []string
	learned, swept, sweeps                          int
	gates                                           []MonitorGateEvent
	checks                                          []RemedyCheckEvent
	scores                                          []ScoreEvent
	ended                                           []GlueEndedEvent
	remines                                         []RemineEvent
}

func (f *fakeScheduledRuns) UnderstandAll(context.Context) error {
	f.sweeps++
	return nil
}

func (f *fakeScheduledRuns) OrgDaily(context.Context) error {
	f.swept++
	return nil
}

func (f *fakeScheduledRuns) StartScores(_ context.Context, e ScoreEvent) error {
	f.scores = append(f.scores, e)
	return nil
}

func (f *fakeScheduledRuns) GlueEnded(_ context.Context, e GlueEndedEvent) error {
	f.ended = append(f.ended, e)
	return nil
}

func (f *fakeScheduledRuns) RemineNow(_ context.Context, e RemineEvent) error {
	f.remines = append(f.remines, e)
	return nil
}

func (f *fakeScheduledRuns) RefreshUnderstanding(_ context.Context, family string) error {
	f.understood = append(f.understood, family)
	return nil
}

func TestRouteEventsSendsTheRemine(t *testing.T) {
	runs := &fakeScheduledRuns{}
	route := RouteEvents(nil, runs)
	if _, err := route(context.Background(), json.RawMessage(`{"remineFamilies":{"dryRun":true}}`)); err != nil || len(runs.remines) != 1 || !runs.remines[0].DryRun {
		t.Fatalf("remines %v err %v", runs.remines, err)
	}
}

func TestRouteEventsSendsTheOrgEvents(t *testing.T) {
	runs := &fakeScheduledRuns{}
	route := RouteEvents(nil, runs)
	for _, raw := range []string{`{"orgDaily":"daily"}`, `{"scoreDaily":{"job":"ceap-dev-score","programs":[{"program":"p"}]}}`,
		`{"glueEnded":{"jobName":"ceap-dev-brain","jobRunId":"jr_1","state":"SUCCEEDED"}}`} {
		if _, err := route(context.Background(), json.RawMessage(raw)); err != nil {
			t.Fatal(err)
		}
	}
	if runs.swept != 1 || len(runs.scores) != 1 || len(runs.scores[0].Programs) != 1 || len(runs.ended) != 1 || runs.ended[0].JobRunID != "jr_1" {
		t.Fatalf("runs = %+v", runs)
	}
}

func (f *fakeScheduledRuns) MonitorGate(_ context.Context, e MonitorGateEvent) error {
	f.gates = append(f.gates, e)
	return nil
}

func (f *fakeScheduledRuns) RemedyCheck(_ context.Context, e RemedyCheckEvent) error {
	f.checks = append(f.checks, e)
	return nil
}

func TestRouteEventsSendsTheMonitorGate(t *testing.T) {
	runs := &fakeScheduledRuns{}
	route := RouteEvents(nil, runs)
	raw := `{"monitorGate":{"dataset":"olist_orders_full","version":2,"readyAt":"2026-12-16T01:00:00Z","phase":"start"}}`
	if _, err := route(context.Background(), json.RawMessage(raw)); err != nil {
		t.Fatal(err)
	}
	if len(runs.gates) != 1 || runs.gates[0].Dataset != "olist_orders_full" || runs.gates[0].Phase != "start" {
		t.Fatalf("gates = %+v", runs.gates)
	}
}

func TestRouteEventsSendsTheRemedyCheck(t *testing.T) {
	runs := &fakeScheduledRuns{}
	raw := `{"remedyCheck":{"ref":"low-score-risk@olist_orders_full","dataVersion":108}}`
	if _, err := RouteEvents(nil, runs)(context.Background(), json.RawMessage(raw)); err != nil {
		t.Fatal(err)
	}
	if len(runs.checks) != 1 || runs.checks[0].DataVersion != 108 {
		t.Fatalf("checks = %+v", runs.checks)
	}
}

func (f *fakeScheduledRuns) ArchiveAudit(_ context.Context, raw json.RawMessage) (bool, error) {
	return strings.Contains(string(raw), "aws:dynamodb"), nil
}

func (f *fakeScheduledRuns) AskFamily(_ context.Context, id string) error {
	f.asked = append(f.asked, id)
	return nil
}

func (f *fakeScheduledRuns) ReadBrief(_ context.Context, id string) error {
	f.briefs = append(f.briefs, id)
	return nil
}

func (f *fakeScheduledRuns) LearnBrains(context.Context) error {
	f.learned++
	return nil
}

func (f *fakeScheduledRuns) RefreshHome(_ context.Context, datasetID, programID string) error {
	f.refreshed = append(f.refreshed, datasetID+"|"+programID)
	return nil
}

func (f *fakeScheduledRuns) MineQuestions(_ context.Context, id string) (business.Stored, error) {
	f.mined = append(f.mined, id)
	return business.Stored{}, nil
}

func (f *fakeScheduledRuns) CaptureReceiptsFile(_ context.Context, key string) error {
	f.files = append(f.files, key)
	return nil
}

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
	if _, err := route(context.Background(), json.RawMessage(`{"receiptsFile":"handoff/w/r.receipts.jsonl"}`)); err != nil || len(runs.files) != 1 {
		t.Fatalf("files %v err %v", runs.files, err)
	}
	if _, err := route(context.Background(), json.RawMessage(`{"mineQuestions":"olist"}`)); err != nil || len(runs.mined) != 1 {
		t.Fatalf("mined %v err %v", runs.mined, err)
	}
	if _, err := route(context.Background(), json.RawMessage(`{"refreshHome":"olist"}`)); err != nil {
		t.Fatal(err)
	}
	if _, err := route(context.Background(), json.RawMessage(`{"refreshProgram":"campaign-reviews-olist"}`)); err != nil {
		t.Fatal(err)
	}
	if len(runs.refreshed) != 2 || runs.refreshed[0] != "olist|" || runs.refreshed[1] != "|campaign-reviews-olist" {
		t.Fatalf("refreshed %v", runs.refreshed)
	}
	if _, err := route(context.Background(), json.RawMessage(`[1]`)); err == nil {
		t.Fatal("want an error for an unknown event")
	}
}

func TestRouteEventsStartsTheWeeklyLearn(t *testing.T) {
	runs := &fakeScheduledRuns{}
	route := RouteEvents(nil, runs)
	if _, err := route(context.Background(), json.RawMessage(`{"learnBrains":"weekly"}`)); err != nil || runs.learned != 1 {
		t.Fatalf("learn brains: %d %v", runs.learned, err)
	}
}

func TestRouteEventsReadsABrief(t *testing.T) {
	runs := &fakeScheduledRuns{}
	route := RouteEvents(nil, runs)
	if _, err := route(context.Background(), json.RawMessage(`{"readBrief":"olist"}`)); err != nil || len(runs.briefs) != 1 || runs.briefs[0] != "olist" {
		t.Fatalf("briefs %v err %v", runs.briefs, err)
	}
}

func TestRouteEventsStartsTheHourlyUnderstanding(t *testing.T) {
	runs := &fakeScheduledRuns{}
	if _, err := RouteEvents(nil, runs)(context.Background(), json.RawMessage(`{"understandAll":"hourly"}`)); err != nil || runs.sweeps != 1 {
		t.Fatalf("%v %d", err, runs.sweeps)
	}
}
