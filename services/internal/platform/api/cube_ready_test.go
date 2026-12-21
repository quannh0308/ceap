package api

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

type keptEvents struct {
	types   []string
	details []any
}

func (k *keptEvents) Publish(_ context.Context, detailType string, detail any) error {
	k.types = append(k.types, detailType)
	k.details = append(k.details, detail)
	return nil
}

func endCubeRun(t *testing.T, state string) *keptEvents {
	t.Helper()
	events, _ := endCubeRunTimed(t, state)
	return events
}

func endCubeRunTimed(t *testing.T, state string) (*keptEvents, *fakeTimeline) {
	t.Helper()
	plan, _ := json.Marshal(cube.Plan{Dataset: "nyc_yellow", Version: 3})
	now := time.Date(2026, 12, 19, 14, 0, 0, 0, time.UTC)
	events := &keptEvents{}
	runs := &fakeCubeRuns{args: map[string]string{"--plan": string(plan)}}
	rec := &fakeTimeline{}
	s := NewServer(config.Config{}, Deps{Glue: runs, Events: events, Datasets: &fakeDatasets{}, DatasetVersions: listedVersions{}, Timeline: rec,
		Home: HomeDeps{Blobs: &memBlobs{items: map[string][]byte{}}, CubeJob: "ceap-dev-cube"}, Now: func() time.Time { return now }})
	if err := s.GlueEnded(context.Background(), GlueEndedEvent{JobName: "ceap-dev-cube", JobRunID: "jr_9", State: state}); err != nil {
		t.Fatal(err)
	}
	return events, rec
}

func TestAnEndedCubeRunClosesItsTimelineStepWhateverStartedIt(t *testing.T) {
	for state, outcome := range map[string]string{"SUCCEEDED": "", "FAILED": "failed"} {
		_, rec := endCubeRunTimed(t, state)
		if !slices.Contains(rec.wrote, "finish nyc_yellow cube "+outcome) {
			t.Errorf("%s wrote %v", state, rec.wrote)
		}
	}
}

func TestASucceededCubeRunSendsCubeReady(t *testing.T) {
	events := endCubeRun(t, "SUCCEEDED")
	if len(events.types) != 1 || events.types[0] != CubeReadyType {
		t.Fatalf("events %v", events.types)
	}
	want := CubeReadyEvent{Dataset: "nyc_yellow", Version: 3, Family: "nyc_yellow", CubeRunID: "jr_9"}
	if events.details[0] != want {
		t.Fatalf("detail %+v", events.details[0])
	}
}

func TestACubeRunThatDidNotSucceedSendsNoCubeReady(t *testing.T) {
	for _, state := range []string{"FAILED", "STOPPED", "TIMEOUT", "ERROR"} {
		if events := endCubeRun(t, state); len(events.types) != 0 {
			t.Errorf("%s sent %v", state, events.types)
		}
	}
}
