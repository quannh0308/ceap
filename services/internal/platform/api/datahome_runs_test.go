package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestTheLearnRunKeepsItsGlueRunID(t *testing.T) {
	got := runsOf(home.Facts{}, brain.State{LearnedAt: "2026-12-16T03:00:00Z", RunID: "jr_1"})["brain"]
	if got.ID != "jr_1" || got.Started != "" {
		t.Fatalf("run %+v", got)
	}
	old := runsOf(home.Facts{}, brain.State{LearnedAt: "2026-12-16T03:00:00Z"})["brain"].ID
	if old != "learn run of 2026-12-16T03:00:00Z" {
		t.Fatalf("fallback id %q", old)
	}
}
