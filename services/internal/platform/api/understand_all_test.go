package api

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/timeline"
)

type recordingCubes struct{ plans []cube.Plan }

func (r *recordingCubes) StartCube(_ context.Context, _ string, p cube.Plan, _, _ int) error {
	r.plans = append(r.plans, p)
	return nil
}

func newSweepFixture(t *testing.T) (*Server, homeFixture, *recordingCubes, *payloadInvoker) {
	t.Helper()
	h := newHomeFixture()
	cat := newShopCatalog()
	fare := pcol("fare_amount", "double", 500, 1000, 0)
	fare.Mean = ptrTo(12.0)
	miles := pcol("trip_distance", "double", 500, 1000, 0)
	miles.Mean = ptrTo(3.0)
	cat.sets["taxi_trips"] = dataset.Dataset{ID: "taxi_trips", Version: 2, Status: dataset.StatusReady, RowCount: 1000, Schema: dataset.Schema{Status: dataset.SchemaConfirmed, TimeColumn: "tpep_pickup_datetime"}}
	cat.profiles["taxi_trips"] = []dataset.ColumnProfile{pdate("tpep_pickup_datetime", 1000, 0), pdate("tpep_dropoff_datetime", 1000, 0), pcol("pu_location_id", "bigint", 200, 1000, 0), fare, miles}
	h.deps.DatasetVersions, h.deps.Profiles, h.deps.Datasets = cat, cat, cat
	var sets []dataset.Dataset
	for id := range cat.sets {
		sets = append(sets, cat.sets[id])
	}
	cubes, inv := &recordingCubes{}, &payloadInvoker{}
	h.deps.Catalog = &fakeCatalog{datasets: sets}
	h.deps.Home.Cubes, h.deps.Home.CubeJob = cubes, "ceap-dev-cube"
	h.deps.AskLater = LambdaMiner{Client: inv, Function: "ceap-dev-api"}
	return NewServer(config.Config{}, h.deps), h, cubes, inv
}

func TestTheSweepStartsTheCubeOfAVersionThatNeverGotOneThenAsksItsQuestions(t *testing.T) {
	ctx := context.Background()
	s, h, cubes, inv := newSweepFixture(t)
	f, _, err := s.loadFamily(ctx, "taxi_trips")
	if err != nil {
		t.Fatal(err)
	}
	p, ok, err := s.storyMember(ctx, f)
	if err != nil || !ok {
		t.Fatalf("the taxi family has no story member: %v", err)
	}
	started, err := s.understandMissing(ctx)
	if err != nil || len(started) != 1 || started[0].Family != "taxi_trips" || started[0].Step != StepCube || len(cubes.plans) != 1 || cubes.plans[0].Dataset != p.Dataset {
		t.Fatalf("first sweep %+v %v, cubes %d", started, err, len(cubes.plans))
	}
	if again, err := s.understandMissing(ctx); err != nil || len(again) != 0 || len(cubes.plans) != 1 {
		t.Fatalf("a building cube is left alone: %+v %v", again, err)
	}
	built, _ := json.Marshal(cube.State{Status: cube.StatusBuilt, Version: p.Version, At: "2026-12-19T10:00:00Z"})
	h.blobs.items[fmt.Sprintf("CUBE#%s/VERSION#%06d", p.Dataset, p.Version)] = built
	started, err = s.understandMissing(ctx)
	if err != nil || len(started) != 1 || started[0].Step != StepQuestions || len(inv.payloads) != 1 || inv.payloads[0] != `{"askFamily":"taxi_trips"}` {
		t.Fatalf("built cube sweep %+v %v %v", started, err, inv.payloads)
	}
}

// Order lines once counted on their own shipping deadline. Now their plan reads the order's purchase date, so the
// sweep builds the cube again; a cube built on that date is left alone.
func TestTheSweepBuildsAgainACubeThatReadTheWrongTime(t *testing.T) {
	st := cube.State{Status: cube.StatusBuilt}
	p := cube.Plan{TimeFrom: &cube.TimeLink{Dataset: "olist_orders", Column: "order_purchase_timestamp"}}
	if st.ReadsTimeOf(p) {
		t.Fatal("a cube built on the shipping deadline reads the purchase date")
	}
	if !needsCube(st, true, p) || !needsCube(cube.State{Status: cube.StatusSkipped}, true, cube.Plan{}) {
		t.Fatal("a cube on the wrong time, or one a load skipped before its table had a shape, needs a build")
	}
	st.TimeFrom = "olist_orders.order_purchase_timestamp"
	if !st.ReadsTimeOf(p) || !(cube.State{}).ReadsTimeOf(cube.Plan{}) || needsCube(st, true, p) || needsCube(cube.State{Status: cube.StatusBuilding}, true, p) {
		t.Fatal("a cube on the plan's own time, or one building, needs no new build")
	}
}

// A sweep cube build whose end event was missed still reads as built, and a model run that lost a race to make its
// result table runs once more: a second failure is left for a person.
func TestTheSweepClosesABuiltCubeStepAndRetriesAModelThatFailedOnce(t *testing.T) {
	ctx := context.Background()
	s, h, _, _ := newSweepFixture(t)
	f, _, _ := s.loadFamily(ctx, "taxi_trips")
	p, _, _ := s.storyMember(ctx, f)
	started := time.Date(2026, 12, 21, 4, 54, 35, 41_000_000, time.UTC)
	rec := &fakeTimeline{marks: []timeline.Mark{{Step: timeline.StepCube, StartedAt: started, LastStarted: started}}}
	built, _ := json.Marshal(cube.State{Status: cube.StatusBuilt, Version: p.Version, At: "2026-12-21T04:58:20Z"})
	h.blobs.items[fmt.Sprintf("CUBE#%s/VERSION#%06d", p.Dataset, p.Version)] = built
	run := func(id, state, at string) json.RawMessage {
		return json.RawMessage(fmt.Sprintf(`{"finder":"forecast","runId":%q,"state":%q,"at":%q}`, id, state, at))
	}
	for _, tc := range []struct {
		runs  []json.RawMessage
		retry bool
	}{
		{[]json.RawMessage{run("ok1", "succeeded", "2026-12-20T22:01:37Z"), run("f1", "failed", "2026-12-20T22:02:39Z")}, true},
		{[]json.RawMessage{run("f1", "failed", "2026-12-20T22:02:39Z"), run("f2", "failed", "2026-12-21T05:00:00Z")}, false},
	} {
		events := &keptEvents{}
		rec.wrote = nil
		s.deps.Timeline, s.deps.Events, s.deps.Home.Blobs = rec, events, runBlobs{memBlobs: h.blobs, runs: tc.runs}
		step, err := s.understandFamily(ctx, "taxi_trips")
		if err != nil || !slices.Contains(rec.wrote, "finish "+p.Dataset+" cube ") {
			t.Fatalf("step %q %v wrote %v", step, err, rec.wrote)
		}
		retried := step == StepModels && len(events.details) == 1 && events.details[0].(CubeReadyEvent).CubeRunID == "retry-f1"
		if retried != tc.retry || !tc.retry && len(events.details) != 0 {
			t.Errorf("retry %v: step %q events %+v", tc.retry, step, events.details)
		}
	}
}

// FHV holds its pickup zone as a double, so its first cube wrote "161.0" and no zone lookup named it; the sweep
// builds that cube again once, and leaves a whole-number cube or an integer zone column alone.
func TestTheSweepBuildsAgainATripCubeWithDecimalZoneIDs(t *testing.T) {
	zone := func(kind string) home.Family {
		return home.Family{Members: []home.Member{{Table: business.Table{Dataset: "fhv_trips", Columns: []dataset.ColumnProfile{{Name: "p_ulocation_id", Type: kind}}}}}}
	}
	p := cube.Plan{Dataset: "fhv_trips", Shape: cube.ShapeTrip, Place: "p_ulocation_id"}
	built := cube.State{Status: cube.StatusBuilt}
	if !decimalPlaces(built, p, zone("double")) {
		t.Fatal("a cube of decimal zone ids is not built again")
	}
	whole := built
	whole.PlaceIDs = "whole"
	if decimalPlaces(whole, p, zone("double")) || decimalPlaces(built, p, zone("bigint")) || decimalPlaces(cube.State{Status: cube.StatusBuilding}, p, zone("double")) {
		t.Fatal("a whole-number cube, an integer zone column or a cube building needs no new build")
	}
}
