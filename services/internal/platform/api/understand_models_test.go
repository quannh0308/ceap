package api

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/finders"
)

func TestTheCatchUpReadsEachStoryVersionWithItsCubeState(t *testing.T) {
	ctx := context.Background()
	s, h, _, _ := newSweepFixture(t)
	got, err := s.UnderstandCandidates(ctx)
	if err != nil || len(got) != 1 || got[0].Family != "taxi_trips" || got[0].Dataset != "taxi_trips" || got[0].Version != 2 || got[0].Cube != finders.CubeNone {
		t.Fatalf("candidates %+v %v", got, err)
	}
	built, _ := json.Marshal(cube.State{Status: cube.StatusBuilt, Version: 2, Cells: 4321})
	h.blobs.items[fmt.Sprintf("CUBE#taxi_trips/VERSION#%06d", 2)] = built
	got, _ = s.UnderstandCandidates(ctx)
	if got[0].Cube != finders.CubeBuilt {
		t.Fatalf("candidates %+v", got)
	}
	out, err := RouteEvents(nil, s)(ctx, json.RawMessage(`{"pickFinders":{"id":"taxi_trips","version":2}}`))
	picked, ok := out.(finders.Picked)
	if err != nil || !ok || picked.Shape != cube.ShapeTrip || picked.Cells != 4321 || picked.Entity != "pu_location_id" {
		t.Fatalf("picked %+v %v", out, err)
	}
	out, err = RouteEvents(nil, s)(ctx, json.RawMessage(`{"understandCandidates":"catch-up"}`))
	if list, ok := out.([]finders.Candidate); err != nil || !ok || len(list) != 1 {
		t.Fatalf("routed candidates %+v %v", out, err)
	}
}

func TestPickFindersRefusesABadDatasetID(t *testing.T) {
	s, _, _, _ := newSweepFixture(t)
	if _, err := s.PickFinders(context.Background(), CubePlanEvent{ID: "../x", Version: 1}); err == nil {
		t.Fatal("a bad id should be refused")
	}
}
