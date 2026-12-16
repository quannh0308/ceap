//go:build smoke

package smoke

import (
	"context"
	"fmt"
	"strconv"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const resultsQuery = `SELECT count(*), count_if(confidence < 0.9) FROM "s3tablescatalog/ceap-%s-tables"."ceap"."results" WHERE run_id = ?`

func startApprovedLiveRun(ctx context.Context, t *testing.T, api *client.API, programID string) gen.Run {
	t.Helper()
	started, err := api.StartRun(ctx, programID, gen.PreviewRequest{})
	if err != nil || started.Status != "awaiting_approval" {
		t.Fatalf("started = %+v, err %v", started, err)
	}
	if _, err := api.StartRun(ctx, programID, gen.PreviewRequest{}); err == nil {
		t.Fatal("a second live run of the same day started")
	}
	approved, err := api.ApproveRun(ctx, started.RunId, "approve")
	if err != nil || approved.Status != "running" || approved.ApprovedBy == "" {
		t.Fatalf("approved = %+v, err %v", approved, err)
	}
	if _, err := api.ApproveRun(ctx, started.RunId, "approve"); err == nil {
		t.Fatal("a run was approved twice")
	}
	return waitForPreview(ctx, t, api, started.RunId)
}

func countResults(ctx context.Context, t *testing.T, runID string) (total, low int) {
	t.Helper()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	reader := chooser.NewAthenaGapReader(athena.NewFromConfig(cfg), "ceap-"+stage, "unused", dataset.SleepContext)
	sql := fmt.Sprintf(resultsQuery, stage)
	for deadline := time.Now().Add(5 * time.Minute); time.Now().Before(deadline); time.Sleep(15 * time.Second) {
		rows, err := reader.QueryRows(ctx, sql, []string{"'" + runID + "'"})
		if err != nil {
			t.Fatal(err)
		}
		total, _ = strconv.Atoi(rows[0][0])
		low, _ = strconv.Atoi(rows[0][1])
		if total > 0 {
			return total, low
		}
	}
	return total, low
}

func TestLiveRunOfCatalogFillWritesOnlyConfidentFills(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	datasetID, programID := "smoke_fill_"+stamp, "smoke-fill-"+stamp
	confirmRetailDataset(ctx, t, api, datasetID)
	draft := draftFromTemplate(ctx, t, api, datasetID, programID)
	if _, _, err := api.CreateProgram(ctx, draft.SpecYaml, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	run := startApprovedLiveRun(ctx, t, api, programID)
	if run.Status != "succeeded" || run.Autofill == nil || len(run.Autofill.Masked) != 1 {
		t.Fatalf("run = %+v, error %+v", run, run.Error)
	}
	masked := run.Autofill.Masked[0]
	if masked.Accuracy < 0.9 || masked.BlockedLowAccuracy || run.Autofill.Fills["description"] == 0 {
		t.Fatalf("autofill = %+v", run.Autofill)
	}
	total, low := countResults(ctx, t, run.RunId)
	if total != run.Autofill.Fills["description"] || low != 0 {
		t.Fatalf("results rows %d, below 0.9 %d, want %d and 0", total, low, run.Autofill.Fills["description"])
	}
}
