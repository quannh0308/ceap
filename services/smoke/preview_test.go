//go:build smoke

package smoke

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

var knownGaps = filepath.Join("..", "..", "fixtures", "known_gaps.json")

func readKnownGaps(t *testing.T, program string) int {
	t.Helper()
	raw, err := os.ReadFile(knownGaps)
	if err != nil {
		t.Fatal(err)
	}
	var counts map[string]int
	if err := json.Unmarshal(raw, &counts); err != nil {
		t.Fatal(err)
	}
	return counts[program]
}

func waitForPreview(ctx context.Context, t *testing.T, api *client.API, runID string) gen.Run {
	t.Helper()
	deadline := time.Now().Add(65 * time.Minute)
	for time.Now().Before(deadline) {
		run, err := api.FetchRun(ctx, runID)
		if err != nil {
			t.Fatal(err)
		}
		if run.Status != "running" {
			return run
		}
		time.Sleep(5 * time.Second)
	}
	t.Fatalf("run %s is still running", runID)
	return gen.Run{}
}

func TestDryRunOfCatalogFillFindsTheKnownGaps(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	datasetID, programID := "smoke_preview_"+stamp, "smoke-preview-"+stamp
	confirmRetailDataset(ctx, t, api, datasetID)
	draft := draftFromTemplate(ctx, t, api, datasetID, programID)
	if _, _, err := api.CreateProgram(ctx, draft.SpecYaml, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	started, err := api.StartPreview(ctx, programID, gen.PreviewRequest{})
	if err != nil || started.Status != "running" {
		t.Fatalf("started = %+v, err %v", started, err)
	}
	if _, err := api.StartPreview(ctx, programID, gen.PreviewRequest{}); err == nil {
		t.Fatal("a second dry run of the same day started")
	}
	run := waitForPreview(ctx, t, api, started.RunId)
	if run.Status != "succeeded" || run.Preview == nil {
		t.Fatalf("run = %+v, error %+v", run, run.Error)
	}
	want := readKnownGaps(t, "catalog-fill")
	p := run.Preview
	if p.GapsFound != want || p.EligibleGaps+p.NotEligible["exclude:discontinued"] != want || len(p.Sample) == 0 {
		t.Fatalf("preview = %+v, want %d gaps", p, want)
	}
}
