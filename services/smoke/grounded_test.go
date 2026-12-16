//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const groundedApp = "rag-enrich"

func readGroundedDataset() string {
	if id := os.Getenv("CEAP_SMOKE_GROUNDED_DATASET"); id != "" {
		return id
	}
	return "online_retail"
}

func readyReference(ctx context.Context, t *testing.T, api *client.API) string {
	t.Helper()
	id := "retail_catalog"
	if d, err := api.FetchDataset(ctx, id); err == nil && d.Status == gen.READY {
		return id
	}
	if d := uploadFixture(ctx, t, api, id, filepath.Join("..", "..", "fixtures", "retail_catalog.csv")); d.Status != gen.READY {
		t.Fatalf("reference dataset %+v, want READY", d)
	}
	return id
}

func indexDescriptions(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, datasetID, programID string) gen.ConnectorRun {
	t.Helper()
	cfg := map[string]string{"program": programID, "text_columns": "catalog_text", "source_column": "stock_code"}
	enabled, err := c.EnableConnectorWithResponse(ctx, groundedApp, datasetID, gen.ConnectorEnable{Config: cfg})
	if err != nil || enabled.JSON200 == nil {
		t.Fatalf("enable the index connector: %v %s", err, enabled.Body)
	}
	t.Cleanup(func() {
		out, err := c.DisableConnectorWithResponse(context.Background(), groundedApp, datasetID)
		if err != nil || out.StatusCode() != http.StatusNoContent {
			t.Errorf("disable the index connector: %v", err)
		}
	})
	resp, err := c.RunConnectorWithResponse(ctx, groundedApp, datasetID)
	if err != nil || resp.JSON202 == nil {
		t.Fatalf("run the index connector: %v %s", err, resp.Body)
	}
	return waitForIndexRun(ctx, t, c, resp.JSON202.RunId)
}

func waitForIndexRun(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, runID string) gen.ConnectorRun {
	t.Helper()
	for ctx.Err() == nil {
		got, err := c.GetConnectorRunWithResponse(ctx, runID)
		if err != nil || got.JSON200 == nil {
			t.Fatalf("read connector run %s: %v", runID, err)
		}
		if s := got.JSON200.Status; s == gen.ConnectorRunStatusIndexed || s == gen.ConnectorRunStatusFailed {
			return *got.JSON200
		}
		time.Sleep(10 * time.Second)
	}
	t.Fatalf("index run %s did not end", runID)
	return gen.ConnectorRun{}
}

func createGroundedProgram(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, datasetID, programID string) {
	t.Helper()
	installTemplateApp(ctx, t, "catalog-fill-grounded")
	api := signInAPI(ctx, t)
	template := "catalog-fill-grounded"
	draft, err := api.DraftProgram(ctx, gen.ProgramDraftRequest{DatasetId: datasetID, Template: &template})
	if err != nil || len(draft.Problems) > 0 {
		t.Fatalf("draft %+v: %v", draft, err)
	}
	spec := strings.Replace(draft.SpecYaml, "program: "+template, "program: "+programID, 1)
	if _, _, err := api.CreateProgram(ctx, spec, draft.GapsSql); err != nil {
		t.Fatal(err)
	}
	apps, err := c.ListProgramAppsWithResponse(ctx, programID)
	if err != nil || apps.JSON200 == nil || !slices.ContainsFunc(apps.JSON200.Items, func(e gen.AppEnable) bool { return e.AppId == groundedApp }) {
		t.Fatalf("creation did not enable %s: %v %s", groundedApp, err, apps.Body)
	}
}

func TestGroundedEnrichAnswersTheMaskedCheckFromTheCatalogText(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	c, api := newTokenClient(ctx, t), signInAPI(ctx, t)
	datasetID, programID := readGroundedDataset(), "smoke-grounded-"+time.Now().UTC().Format("200601021504")
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	cfn := cloudformation.NewFromConfig(cfg)
	reinstallFresh(ctx, t, c, cfn, groundedApp)
	installed := installSmokeApp(ctx, t, c, groundedApp)
	waitForAppStack(ctx, t, cfn, aws.ToString(installed.StackName))
	t.Logf("install %s stack status %s", aws.ToString(installed.StackName), aws.ToString(installed.StackStatus))
	indexed := indexDescriptions(ctx, t, c, readyReference(ctx, t, api), programID)
	if indexed.Status != gen.ConnectorRunStatusIndexed {
		t.Fatalf("index run %+v", indexed)
	}
	t.Logf("index: %s", indexed.Reason)
	createGroundedProgram(ctx, t, c, datasetID, programID)
	started, err := api.StartPreview(ctx, programID, gen.PreviewRequest{})
	if err != nil {
		t.Fatal(err)
	}
	run := waitForPreview(ctx, t, api, started.RunId)
	if run.Status != "succeeded" || run.Enrich == nil || len(run.Enrich.Masked) == 0 {
		t.Fatalf("run %+v error %+v", run, run.Error)
	}
	e := run.Enrich
	t.Logf("masked %+v calls %d spent $%.5f estimated $%.5f no-fill %v", e.Masked, e.Calls, e.SpentUsd, e.EstimatedUsd, e.NoFill)
	if e.SpentUsd > e.CapUsd || e.Masked[0].Masked == 0 {
		t.Fatalf("enrich %+v", e)
	}
	logCitations(t, run)
}

func reinstallFresh(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, cfn *cloudformation.Client, id string) {
	t.Helper()
	removeIfInstalled(t, c, id)
	stack := "ceap-" + os.Getenv("CEAP_SMOKE_STAGE") + "-app-" + id
	for ctx.Err() == nil {
		got, err := c.GetAppWithResponse(ctx, id)
		if err != nil || got.JSON200 == nil {
			t.Fatalf("read app %s: %v", id, err)
		}
		_, missing := cfn.DescribeStacks(ctx, &cloudformation.DescribeStacksInput{StackName: aws.String(stack)})
		if got.JSON200.Installed == nil && missing != nil {
			return
		}
		time.Sleep(10 * time.Second)
	}
}

func logCitations(t *testing.T, run gen.Run) {
	t.Helper()
	if run.Preview == nil {
		return
	}
	for _, s := range run.Preview.Sample {
		if s.Citations != nil && len(*s.Citations) > 0 {
			t.Logf("citation for %s: %s", s.Subject, strings.Join(*s.Citations, " | "))
			return
		}
	}
	t.Log("no sample row carries citations")
}
