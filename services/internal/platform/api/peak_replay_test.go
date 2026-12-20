package api

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

type fakeReplayJobs struct{ origins, runs []string }

func (f *fakeReplayJobs) StartReplay(_ context.Context, _ string, _ int, runID, origin string) error {
	f.runs, f.origins = append(f.runs, runID), append(f.origins, origin)
	return nil
}

type fakeTopic struct{ bodies []string }

func (f *fakeTopic) PublishPlan(_ context.Context, body string) (string, error) {
	f.bodies = append(f.bodies, body)
	return "m-1", nil
}

func (f *fakeTopic) Name() string { return "ceap-dev-push-plans-test" }

func TestAPeakReplayStartsTheForecastFromItsOriginAndAFailedRunSaysWhy(t *testing.T) {
	ctx := context.Background()
	_, h, _, _ := newSweepFixture(t)
	origin := openapi_types.Date{Time: time.Date(2016, 11, 30, 0, 0, 0, 0, time.UTC)}
	req := gen.StartPeakReplayRequestObject{Id: "taxi_trips", Body: &gen.StartPeakReplayJSONRequestBody{Origin: origin}}
	got, err := NewServer(config.Config{}, h.deps).StartPeakReplay(ctx, req)
	if c, ok := got.(gen.StartPeakReplay409JSONResponse); err != nil || !ok || c.Code != "no_replay" {
		t.Fatalf("a stage with no replay job answered %+v %v", got, err)
	}
	jobs, topic := &fakeReplayJobs{}, &fakeTopic{}
	runs := runBlobs{memBlobs: h.blobs}
	h.deps.Home.Blobs, h.deps.PeakReplay = runs, PeakReplayDeps{Jobs: jobs, Topic: topic}
	h.deps.FreeAsk.Athena = athenarun.Runner{Client: oneRowAthena{}}
	s := NewServer(config.Config{}, h.deps)
	got, err = s.StartPeakReplay(ctx, req)
	started, ok := got.(gen.StartPeakReplay202JSONResponse)
	if err != nil || !ok || started.State != cube.ReplayForecasting || started.Label != cube.ReplayLabel || len(jobs.origins) != 1 || jobs.origins[0] != "2016-11-30" {
		t.Fatalf("start %+v %v, jobs %+v", got, err, jobs)
	}
	if again, err := s.StartPeakReplay(ctx, req); err != nil || len(jobs.runs) != 1 || again.(gen.StartPeakReplay202JSONResponse).State != cube.ReplayForecasting {
		t.Fatalf("a running replay started again: %+v %v", jobs.runs, err)
	}
	failed, _ := json.Marshal(map[string]any{"dataset": "taxi_trips", "finder": cube.ReplayFinder, "runId": jobs.runs[0], "state": "skipped", "skip": "No forecast: needs 8 weeks of data, this has 3.0."})
	runs.runs = []json.RawMessage{failed}
	h.deps.Home.Blobs = runs
	read, err := NewServer(config.Config{}, h.deps).GetPeakReplay(ctx, gen.GetPeakReplayRequestObject{Id: "taxi_trips"})
	r, ok := read.(gen.GetPeakReplay200JSONResponse)
	if err != nil || !ok || r.State != cube.ReplayFailed || r.Reason == nil || *r.Reason != "No forecast: needs 8 weeks of data, this has 3.0." || len(topic.bodies) != 0 {
		t.Fatalf("read %+v %v", read, err)
	}
	shop := gen.StartPeakReplayRequestObject{Id: "shop_orders", Body: req.Body}
	if got, err := s.StartPeakReplay(ctx, shop); err != nil || got.(gen.StartPeakReplay409JSONResponse).Code != "not_trips" {
		t.Fatalf("data that is not trips answered %+v %v", got, err)
	}
}
