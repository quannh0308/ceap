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

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

var combineDir = filepath.Join("..", "..", "fixtures", "m31")

type combineKnown struct {
	Gaps                  int `json:"gaps"`
	OrdersWithoutCustomer int `json:"orders_without_customer"`
	OrdersWithoutReview   int `json:"orders_without_review"`
}

func readCombineFile(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(combineDir, name))
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func confirmCombineDataset(ctx context.Context, t *testing.T, api *client.API, id, file, key, timeColumn string) {
	t.Helper()
	if d := uploadFixture(ctx, t, api, id, filepath.Join(combineDir, file)); d.Status != gen.READY {
		t.Fatalf("dataset %s = %+v, want READY", id, d)
	}
	d := waitForSchema(ctx, t, api, id)
	pii := []string{}
	if strings.Contains(id, "customers") {
		pii = []string{"email"}
	}
	_, err := api.ConfirmSchema(ctx, id, gen.SchemaConfirmation{
		Version: d.Version, EntityKey: []string{key}, TimeColumn: timeColumn, PiiColumns: pii, Meanings: &d.Schema.Meanings,
	})
	if err != nil {
		t.Fatal(err)
	}
}

func uploadCombineDatasets(ctx context.Context, t *testing.T, api *client.API, prefix string) {
	confirmCombineDataset(ctx, t, api, prefix+"orders", "orders.csv", "order_id", "order_date")
	confirmCombineDataset(ctx, t, api, prefix+"customers", "customers.csv", "customer_id", "signup_date")
	confirmCombineDataset(ctx, t, api, prefix+"reviews", "reviews.csv", "review_id", "review_date")
}

func TestCombinedProgramFindsGapsThatNeedTheJoin(t *testing.T) {
	ctx := context.Background()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	api := signInAPI(ctx, t)
	prefix := os.Getenv("CEAP_SMOKE_M31_PREFIX")
	if prefix == "" {
		prefix = "smoke_m31_"
	}
	if os.Getenv("CEAP_SMOKE_M31_REUSE") == "" {
		uploadCombineDatasets(ctx, t, api, prefix)
	}
	programID := "smoke-m31-" + time.Now().UTC().Format("200601021504")
	t.Cleanup(func() {
		deleteProgramItems(context.Background(), t, dynamodb.NewFromConfig(cfg), "ceap-"+stage+"-state", programID)
	})
	spec := strings.NewReplacer("m31-review-reach", programID, "m31_", prefix).Replace(readCombineFile(t, "program.yaml"))
	if _, _, err := api.CreateProgram(ctx, spec, readCombineFile(t, "gaps.sql")); err != nil {
		t.Fatal(err)
	}
	started, err := api.StartPreview(ctx, programID, gen.PreviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	run := waitForPreview(ctx, t, api, started.RunId)
	checkCombinedRun(t, run, prefix)
	checkRelationFindings(ctx, t, newTokenClient(ctx, t), prefix)
}

func readCombineKnown(t *testing.T) combineKnown {
	t.Helper()
	var known combineKnown
	if err := json.Unmarshal([]byte(readCombineFile(t, "known.json")), &known); err != nil {
		t.Fatal(err)
	}
	return known
}

func checkCombinedRun(t *testing.T, run gen.Run, prefix string) {
	t.Helper()
	if run.Status != "succeeded" || run.Preview == nil || run.DatasetsRead == nil {
		t.Fatalf("run = %+v, error %+v", run, run.Error)
	}
	if want := readCombineKnown(t).Gaps; run.Preview.GapsFound != want {
		t.Fatalf("gaps found = %d, want %d", run.Preview.GapsFound, want)
	}
	read := map[string]string{}
	for _, r := range *run.DatasetsRead {
		read[r.Name] = r.Dataset
	}
	if read["dataset"] != prefix+"orders" || read["customers"] != prefix+"customers" || read["reviews"] != prefix+"reviews" {
		t.Fatalf("datasets read = %+v", *run.DatasetsRead)
	}
	t.Logf("run %s: %d gaps; read %+v", run.RunId, run.Preview.GapsFound, *run.DatasetsRead)
}

func checkRelationFindings(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, prefix string) {
	t.Helper()
	in, err := c.GetDatasetInsightsWithResponse(ctx, prefix+"orders")
	if err != nil || in.JSON200 == nil {
		t.Fatalf("insights: %v", err)
	}
	known := readCombineKnown(t)
	want := map[string]int64{"relation:customers": int64(known.OrdersWithoutCustomer), "relation:reviews": int64(known.OrdersWithoutReview)}
	for i := range in.JSON200.Findings {
		f := &in.JSON200.Findings[i]
		if n, ok := want[f.CheckId]; ok {
			if f.Failing != n {
				t.Fatalf("%s failing = %d, want %d", f.CheckId, f.Failing, n)
			}
			t.Logf("%s: %s", f.CheckId, f.Explain)
			delete(want, f.CheckId)
		}
	}
	if len(want) > 0 {
		t.Fatalf("missing relation findings %v", want)
	}
}
