package api

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
)

type failingTables struct{ err error }

func (f failingTables) RunQuery(context.Context, string, []string) ([]readout.Row, error) {
	return nil, f.err
}

func modelPageWith(t *testing.T, q readout.QueryRunner) (gen.GetModelPageResponseObject, error) {
	t.Helper()
	ctx := context.Background()
	_, h, _, _ := newSweepFixture(t)
	s0 := NewServer(config.Config{}, h.deps)
	f, _, err := s0.loadFamily(ctx, "taxi_trips")
	if err != nil {
		t.Fatal(err)
	}
	p, _, _ := s0.storyMember(ctx, f)
	run := json.RawMessage(fmt.Sprintf(`{"dataset":%q,"version":%d,"finder":"changes","runId":"jr_1","state":"succeeded","at":"2026-12-19T10:00:00Z","judge":{"name":"move","value":0,"bar":1,"passed":true}}`, p.Dataset, p.Version))
	h.deps.Home.Blobs = runBlobs{memBlobs: h.blobs, runs: []json.RawMessage{run}}
	h.deps.Readouts.Queries = q
	return NewServer(config.Config{}, h.deps).GetModelPage(ctx, gen.GetModelPageRequestObject{Id: "taxi_trips", Finder: gen.FinderNameChanges})
}

func TestAModelPageWhoseQueryFailsSaysItCouldNotRead(t *testing.T) {
	res, err := modelPageWith(t, failingTables{fmt.Errorf("readout query q1: %w: NESTED_WINDOW", readout.ErrQueryFailed)})
	if err != nil {
		t.Fatal(err)
	}
	out := res.(gen.GetModelPage200JSONResponse)
	if out.Hidden == nil || *out.Hidden != findings.CouldNotRead || len(*out.Found) != 0 {
		t.Fatalf("%+v", out)
	}
}

func TestAModelPageWhoseQueryIsStillRunningIsNotCalledFailed(t *testing.T) {
	if _, err := modelPageWith(t, failingTables{fmt.Errorf("readout query q1: %w", readout.ErrPending)}); err == nil {
		t.Fatal("a pending query read as a page")
	}
}
