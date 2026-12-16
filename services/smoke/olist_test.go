//go:build smoke

package smoke

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

var olistDir = filepath.Join("..", "..", "fixtures", "olist")

type olistKnown struct {
	Gaps                int `json:"gaps"`
	EligibleGaps        int `json:"eligible_gaps"`
	OrdersWithoutReview int `json:"orders_without_review"`
}

func readOlistFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(olistDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func TestCombinedProgramOnOlistFindsDeliveredOrdersWithoutAReview(t *testing.T) {
	if os.Getenv("CEAP_SMOKE_OLIST") == "" {
		t.Skip("set CEAP_SMOKE_OLIST=1 when the five Olist datasets are READY on the stage")
	}
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var known olistKnown
	if err := json.Unmarshal([]byte(readOlistFile(t, "known.json")), &known); err != nil {
		t.Fatal(err)
	}
	api := signInAPI(ctx, t)
	programID := "smoke-olist-" + time.Now().UTC().Format("200601021504")
	t.Cleanup(func() {
		deleteProgramItems(context.Background(), t, dynamodb.NewFromConfig(cfg), "ceap-"+stage+"-state", programID)
	})
	spec := strings.Replace(readOlistFile(t, "program.yaml"), "olist-review-reach", programID, 1)
	if _, _, err := api.CreateProgram(ctx, spec, readOlistFile(t, "gaps.sql")); err != nil {
		t.Fatal(err)
	}
	started, err := api.StartPreview(ctx, programID, gen.PreviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	run := waitForPreview(ctx, t, api, started.RunId)
	checkOlistRun(t, run, known)
	checkOlistRelations(ctx, t, newTokenClient(ctx, t), known)
}

func checkOlistRun(t *testing.T, run gen.Run, known olistKnown) {
	t.Helper()
	if run.Status != "succeeded" || run.Preview == nil || run.DatasetsRead == nil {
		t.Fatalf("run = %+v, error %+v", run, run.Error)
	}
	if run.Preview.GapsFound != known.Gaps || run.Preview.EligibleGaps != known.EligibleGaps {
		t.Fatalf("gaps = %d, eligible %d, want %d and %d", run.Preview.GapsFound, run.Preview.EligibleGaps, known.Gaps, known.EligibleGaps)
	}
	t.Logf("run %s: %d gaps, %d eligible; read %+v", run.RunId, run.Preview.GapsFound, run.Preview.EligibleGaps, *run.DatasetsRead)
}

func checkOlistRelations(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, known olistKnown) {
	t.Helper()
	in, err := c.GetDatasetInsightsWithResponse(ctx, "olist_orders_full")
	if err != nil || in.JSON200 == nil {
		t.Fatalf("insights: %v", err)
	}
	found := false
	for i := range in.JSON200.Findings {
		f := &in.JSON200.Findings[i]
		if strings.HasPrefix(f.CheckId, "relation:") {
			t.Logf("%s: %d failing: %s", f.CheckId, f.Failing, f.Explain)
		}
		if f.CheckId == "relation:reviews" {
			found = f.Failing == int64(known.OrdersWithoutReview)
		}
	}
	if !found {
		t.Fatalf("relation:reviews with %d failing not found", known.OrdersWithoutReview)
	}
}
