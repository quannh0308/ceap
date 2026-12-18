package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type fakeCubeRuns struct {
	args    map[string]string
	message string
	settled int
}

func (f *fakeCubeRuns) StartScores(context.Context, org.OwnerReader, string, []json.RawMessage) error {
	return nil
}

func (f *fakeCubeRuns) Settle(context.Context, string, string) error {
	f.settled++
	return nil
}

func (f *fakeCubeRuns) RunArgs(context.Context, string, string) (args map[string]string, message string, err error) {
	return f.args, f.message, nil
}

func TestAStoppedCubeRunReadsNotBuiltWithGluesReason(t *testing.T) {
	blobs := &memBlobs{items: map[string][]byte{}}
	plan, _ := json.Marshal(cube.Plan{Dataset: "card_history", Version: 2})
	now := time.Date(2026, 12, 18, 12, 40, 0, 0, time.UTC)
	if err := cube.MarkBuilding(context.Background(), blobs, "card_history", 2, now); err != nil {
		t.Fatal(err)
	}
	runs := &fakeCubeRuns{args: map[string]string{"--plan": string(plan)}, message: "Job run was stopped"}
	s := NewServer(config.Config{}, Deps{Glue: runs, Home: HomeDeps{Blobs: blobs, CubeJob: "ceap-dev-cube"}, Now: func() time.Time { return now }})
	if err := s.GlueEnded(context.Background(), GlueEndedEvent{JobName: "ceap-dev-cube", JobRunID: "jr_1", State: "STOPPED"}); err != nil {
		t.Fatal(err)
	}
	st, _, err := cube.ReadState(context.Background(), blobs, "card_history", 2)
	if err != nil || st.Status != cube.StatusFailed || !strings.Contains(st.Reason, "the cube job ended stopped: Job run was stopped") || st.Running(now) {
		t.Fatalf("state %+v %v", st, err)
	}
	if runs.settled != 1 {
		t.Error("the run must still settle its cost")
	}
	if err := s.GlueEnded(context.Background(), GlueEndedEvent{JobName: "ceap-dev-checks", JobRunID: "jr_2", State: "FAILED"}); err != nil {
		t.Fatal(err)
	}
}

var _ home.BlobStore = (*memBlobs)(nil)
