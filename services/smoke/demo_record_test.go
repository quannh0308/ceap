//go:build smoke

package smoke

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const demoPaymentDay = 6

type demoRecording struct {
	RecordedAt string          `json:"recordedAt"`
	Dataset    gen.Dataset     `json:"dataset"`
	Profile    json.RawMessage `json:"profile"`
	Insights   json.RawMessage `json:"insights"`
	SpecYaml   string          `json:"specYaml"`
	GapsSQL    string          `json:"gapsSql"`
	DryRun     gen.Run         `json:"dryRun"`
	LiveRun    gen.Run         `json:"liveRun"`
	Readout    json.RawMessage `json:"readout"`
}

func readDemoBodies(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, datasetID, programID string) (profile, insights, readout json.RawMessage) {
	t.Helper()
	p, err := c.GetDatasetProfileWithResponse(ctx, datasetID)
	if err != nil || p.StatusCode() != 200 {
		t.Fatalf("profile: %v", err)
	}
	in, err := c.GetDatasetInsightsWithResponse(ctx, datasetID)
	if err != nil || in.StatusCode() != 200 {
		t.Fatalf("insights: %v", err)
	}
	r, err := c.GetProgramReadoutWithResponse(ctx, programID, &gen.GetProgramReadoutParams{})
	if err != nil {
		t.Fatalf("readout: %v", err)
	}
	return p.Body, in.Body, r.Body
}

func recordDryRun(ctx context.Context, t *testing.T, api *client.API, programID string, req gen.PreviewRequest) gen.Run {
	t.Helper()
	started, err := api.StartPreview(ctx, programID, req)
	if err != nil {
		t.Fatal(err)
	}
	return waitForPreview(ctx, t, api, started.RunId)
}

func recordLiveRun(ctx context.Context, t *testing.T, api *client.API, programID string, req gen.PreviewRequest) gen.Run {
	t.Helper()
	started, err := api.StartRun(ctx, programID, req)
	if err != nil || started.Status != "awaiting_approval" {
		t.Fatalf("started = %+v, err %v", started, err)
	}
	if _, err := api.ApproveRun(ctx, started.RunId, "approve"); err != nil {
		t.Fatal(err)
	}
	return waitForPreview(ctx, t, api, started.RunId)
}

func createDemoFraudCheck(ctx context.Context, t *testing.T, api *client.API, datasetID, programID string) gen.ProgramDraft {
	t.Helper()
	installTemplateApp(ctx, t, "fraud-check")
	template := "fraud-check"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil || len(draft.Problems) > 0 {
		t.Fatalf("draft = %+v, err %v", draft, err)
	}
	spec := strings.Replace(draft.SpecYaml, "program: fraud-check", "program: "+programID, 1)
	draft.GapsSql = shiftPaymentClock(draft.GapsSql, time.Now().UTC())
	if _, _, err := api.CreateProgram(ctx, spec, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	return draft
}

func shiftPaymentClock(gapsSQL string, today time.Time) string {
	start := today.AddDate(0, 0, -demoPaymentDay).Format("2006-01-02")
	return strings.Replace(gapsSQL, "timestamp '2026-01-01 00:00:00'", "timestamp '"+start+" 00:00:00'", 1)
}

func TestRecordFraudCheckDemo(t *testing.T) {
	out, datasetID := os.Getenv("CEAP_DEMO_RECORD"), os.Getenv("CEAP_SMOKE_PAYSIM_DATASET")
	if out == "" || datasetID == "" {
		t.Skip("set CEAP_DEMO_RECORD and CEAP_SMOKE_PAYSIM_DATASET to record the bank demo")
	}
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	api, c := signInAPI(ctx, t), newTokenClient(ctx, t)
	programID := "smoke-demo-fraud-" + time.Now().UTC().Format("200601021504")
	t.Cleanup(func() {
		deleteProgramItems(context.Background(), t, dynamodb.NewFromConfig(cfg), "ceap-"+stage+"-state", programID)
	})
	draft := createDemoFraudCheck(ctx, t, api, datasetID, programID)
	rec := demoRecording{RecordedAt: time.Now().UTC().Format(time.RFC3339), SpecYaml: draft.SpecYaml, GapsSQL: draft.GapsSql}
	req := gen.PreviewRequest{}
	rec.DryRun = recordDryRun(ctx, t, api, programID, req)
	rec.LiveRun = recordLiveRun(ctx, t, api, programID, req)
	if rec.Dataset, err = api.FetchDataset(ctx, datasetID); err != nil {
		t.Fatal(err)
	}
	rec.Profile, rec.Insights, rec.Readout = readDemoBodies(ctx, t, c, datasetID, programID)
	body, err := json.MarshalIndent(rec, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	body = bytes.ReplaceAll(bytes.ReplaceAll(body, []byte(programID), []byte("fraud-check")), []byte(datasetID), []byte("paysim"))
	if who := rec.LiveRun.ApprovedBy; who != nil && *who != "" {
		body = bytes.ReplaceAll(body, []byte(*who), []byte("demo@example.com"))
	}
	if err := os.WriteFile(out, append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Logf("dry run %s %s, live run %s %s", rec.DryRun.RunId, rec.DryRun.Status, rec.LiveRun.RunId, rec.LiveRun.Status)
}
