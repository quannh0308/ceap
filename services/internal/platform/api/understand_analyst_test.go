package api

import (
	"context"
	"encoding/json"
	"testing"
)

func TestThePlanStepAsksNoQueryBecauseTheCheckerRunsItsOwn(t *testing.T) {
	s, _, _, _ := newSweepFixture(t)
	out, err := RouteEvents(nil, s)(context.Background(), json.RawMessage(`{"checkHypothesis":{"op":"plan","family":"taxi_trips","item":{"hypothesis_id":"h1"}}}`))
	if m, ok := out.(map[string]any); err != nil || !ok || len(m) != 0 {
		t.Fatalf("plan %+v %v", out, err)
	}
}

func TestTheAnalystStepsRefuseWhenTheStageHasNoModel(t *testing.T) {
	s, _, _, _ := newSweepFixture(t)
	ctx := context.Background()
	if _, err := RouteEvents(nil, s)(ctx, json.RawMessage(`{"analyst":{"dataset":"taxi_trips","version":2,"family":"taxi_trips"}}`)); err == nil {
		t.Fatal("an analyst run with no model should fail")
	}
	if _, err := s.CheckHypothesis(ctx, CheckRequest{Op: "verdict", Family: "../x"}); err == nil {
		t.Fatal("a bad family should be refused")
	}
	out, err := s.ProposeActions(ctx, ModelBrief{Family: "taxi_trips", Dataset: "taxi_trips", Version: 2})
	if err != nil || out.Skip == "" {
		t.Fatalf("proposals with no Athena %+v %v", out, err)
	}
}
