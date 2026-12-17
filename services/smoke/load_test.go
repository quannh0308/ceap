//go:build smoke

package smoke

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const loadWaitLimit = 60 * time.Minute

type loadStep struct {
	Name     string         `json:"name"`
	Status   string         `json:"status"`
	Seconds  float64        `json:"seconds"`
	Preview  *gen.Preview   `json:"preview,omitempty"`
	Counts   *gen.RunCounts `json:"counts,omitempty"`
	Error    *gen.RunError  `json:"error,omitempty"`
	RunID    string         `json:"runId,omitempty"`
	RowCount int64          `json:"rowCount,omitempty"`
}

func uploadLarge(ctx context.Context, t *testing.T, api *client.API, id, path string) (gen.Dataset, time.Duration) {
	t.Helper()
	file, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	reg := gen.DatasetRegistration{Id: id, Format: gen.Csv, FileName: filepath.Base(path)}
	registered, err := api.RegisterDataset(ctx, reg)
	if err != nil {
		t.Fatal(err)
	}
	if err := client.UploadFile(ctx, http.DefaultClient, *registered.Upload, reg.FileName, file, info.Size()); err != nil {
		t.Fatal(err)
	}
	fetch := func(ctx context.Context) (gen.Dataset, error) { return api.FetchDataset(ctx, id) }
	d, err := client.WaitForDataset(ctx, fetch, wallClock{}, loadWaitLimit)
	if err != nil {
		t.Fatal(err)
	}
	return d, time.Since(start)
}

func confirmLoadDataset(ctx context.Context, t *testing.T, api *client.API, id string) {
	t.Helper()
	d := waitForSchema(ctx, t, api, id)
	timeColumn := "invoice_date"
	if d.Schema.TimeColumn != nil {
		timeColumn = *d.Schema.TimeColumn
	}
	_, err := api.ConfirmSchema(ctx, id, gen.SchemaConfirmation{
		Version: d.Version, EntityKey: []string{"stock_code"}, TimeColumn: timeColumn,
		PiiColumns: d.Schema.PiiColumns, Meanings: &d.Schema.Meanings,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func timeRun(ctx context.Context, t *testing.T, api *client.API, name string, start func() string) loadStep {
	t.Helper()
	began := time.Now()
	run := waitForPreview(ctx, t, api, start())
	step := loadStep{Name: name, Status: string(run.Status), Seconds: time.Since(began).Seconds(), Preview: run.Preview, Counts: run.Counts, Error: run.Error, RunID: run.RunId}
	if step.Preview != nil {
		step.Preview.Sample = nil
	}
	return step
}

func writeLoadReport(t *testing.T, steps []loadStep) {
	t.Helper()
	body, err := json.MarshalIndent(steps, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("load report:\n%s", body)
	if out := os.Getenv("CEAP_LOAD_REPORT"); out != "" {
		if err := os.WriteFile(out, body, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestLoadRunOfALargeCatalog(t *testing.T) {
	ctx := context.Background()
	path := requireEnv(t, "CEAP_LOAD_FILE")
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	datasetID, programID := "load_"+stamp, "load-"+stamp
	d, took := uploadLarge(ctx, t, api, datasetID, path)
	steps := []loadStep{{Name: "upload to READY", Status: string(d.Status), Seconds: took.Seconds(), RowCount: d.RowCount}}
	defer func() { writeLoadReport(t, steps) }()
	if d.Status != gen.READY {
		t.Fatalf("dataset = %+v", d)
	}
	confirmLoadDataset(ctx, t, api, datasetID)
	draft := draftFromTemplate(ctx, t, api, datasetID, programID)
	if _, _, err := api.CreateProgram(ctx, draft.SpecYaml, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	dry := timeRun(ctx, t, api, "dry run", func() string {
		run, err := api.StartPreview(ctx, programID, gen.PreviewRequest{})
		if err != nil {
			t.Fatal(err)
		}
		return run.RunId
	})
	steps = append(steps, dry)
	if dry.Status != "succeeded" {
		t.Fatalf("dry run ended %s: %+v", dry.Status, dry.Error)
	}
	steps = append(steps, timeRun(ctx, t, api, "live run with Auto-fill", func() string {
		return startApprovedLiveRun(ctx, t, api, programID).RunId
	}))
	if live := steps[len(steps)-1]; live.Status != "succeeded" {
		t.Errorf("live run ended %s: %+v", live.Status, live.Error)
	}
}
