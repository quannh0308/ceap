package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type runBlobs struct {
	*memBlobs
	runs []json.RawMessage
}

func (r runBlobs) ListModelRuns(context.Context, string, int) ([]json.RawMessage, error) {
	return r.runs, nil
}

type finderTables struct{}

func (finderTables) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	if strings.Contains(sql, "__find_segments") {
		return []readout.Row{{"zone", "Daytime office", "40"}, {"zone", "Night life", "35"}}, nil
	}
	return nil, nil
}

func TestTheHomeRefreshStoresWhatTheModelsFoundAndTheSummaryReadsIt(t *testing.T) {
	ctx := context.Background()
	_, h, _, _ := newSweepFixture(t)
	s0 := NewServer(config.Config{}, h.deps)
	f, _, err := s0.loadFamily(ctx, "taxi_trips")
	if err != nil {
		t.Fatal(err)
	}
	p, _, _ := s0.storyMember(ctx, f)
	var runs []json.RawMessage
	for _, finder := range []string{"segments", "forecast"} {
		passed := finder == "segments"
		runs = append(runs, json.RawMessage(fmt.Sprintf(`{"dataset":%q,"version":%d,"finder":%q,"runId":"jr_1","state":"succeeded","at":"2026-12-19T10:00:00Z","judge":{"name":"ari","value":0.92,"bar":0.8,"passed":%t}}`,
			p.Dataset, p.Version, finder, passed)))
	}
	runs = append(runs, json.RawMessage(fmt.Sprintf(`{"dataset":%q,"version":%d,"finder":"changes","runId":"jr_2","state":"skipped","at":"2026-12-19T10:00:00Z","skip":"No change finder: under 13 months."}`, p.Dataset, p.Version)))
	h.deps.Home.Blobs = runBlobs{memBlobs: h.blobs, runs: runs}
	h.deps.Readouts.Queries = finderTables{}
	s := NewServer(config.Config{}, h.deps)
	if err := s.refreshFindings(ctx, f); err != nil {
		t.Fatal(err)
	}
	res, err := s.GetModelFindings(ctx, gen.GetModelFindingsRequestObject{Id: "taxi_trips"})
	if err != nil {
		t.Fatal(err)
	}
	out := res.(gen.GetModelFindings200JSONResponse)
	if len(out.Items) != 1 || out.Items[0].Text != "Two kinds of zones: Daytime office and Night life." || out.Items[0].Chip != "Groups, stable 0.9" || out.Items[0].Link != "models/segments" {
		t.Fatalf("items %+v", out.Items)
	}
	if len(out.Skipped) != 1 || out.Skipped[0].Reason != "No change finder: under 13 months." {
		t.Fatalf("skipped %+v", out.Skipped)
	}
}

func TestAFamilyWithNoFinderRunsShowsAnEmptyCard(t *testing.T) {
	_, h, _, _ := newSweepFixture(t)
	s := NewServer(config.Config{}, h.deps)
	res, err := s.GetModelFindings(context.Background(), gen.GetModelFindingsRequestObject{Id: "taxi_trips"})
	if err != nil {
		t.Fatal(err)
	}
	if out := res.(gen.GetModelFindings200JSONResponse); len(out.Items) != 0 || out.Version != nil {
		t.Fatalf("%+v", out)
	}
}
