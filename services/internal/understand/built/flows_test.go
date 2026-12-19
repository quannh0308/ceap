package built

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

type fakeFlows struct {
	flows pipeline.Flows
	err   error
}

func (f fakeFlows) ReadFlows(context.Context, string) (pipeline.Flows, error) { return f.flows, f.err }

func TestFlowsEngineerAddsTheResourcesToTheSnapshot(t *testing.T) {
	now := time.Date(2026, 12, 19, 21, 0, 0, 0, time.UTC)
	s, _, _, _ := nycSnapshots(t, now)
	step := pipeline.FlowStep{Name: "Train", Engineer: &pipeline.StepEngineer{Service: "glue", Resource: "ceap-dev-train"}}
	s.Engineer = FlowsEngineer{Flows: fakeFlows{flows: pipeline.Flows{Live: []pipeline.Flow{{Title: "Relearn", Steps: []pipeline.FlowStep{step}}}}}}
	if err := s.Write(t.Context(), "nyc_yellow"); err != nil {
		t.Fatal(err)
	}
	b, _, _ := s.ReadBuilt(t.Context(), "nyc_yellow")
	if last := b.Items[len(b.Items)-1]; last.Engineer != "ceap-dev-train" || last.Purpose != "Relearn: Train" {
		t.Errorf("last item %+v", last)
	}
	s.Now = func() time.Time { return now.Add(24 * time.Hour) }
	s.Engineer = FlowsEngineer{Flows: fakeFlows{err: errors.New("cold")}}
	if err := s.Write(t.Context(), "nyc_yellow"); err == nil {
		t.Error("a failed flows read wrote a snapshot")
	}
}
