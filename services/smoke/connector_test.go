//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const (
	connectorApp     = "csv-url-connector"
	connectorDataset = "smoke_connector"
	defaultCSVURL    = "https://raw.githubusercontent.com/quannh0308/ceap/main/fixtures/online_retail.csv"
)

func readCSVURL() string {
	if u := os.Getenv("CEAP_SMOKE_CSV_URL"); u != "" {
		return u
	}
	return defaultCSVURL
}

func enableSmokeConnector(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, url string) {
	enableConnectorFor(ctx, t, c, connectorDataset, url)
}

func enableConnectorFor(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, datasetID, url string) {
	t.Helper()
	resp, err := c.EnableConnectorWithResponse(ctx, connectorApp, datasetID, gen.ConnectorEnable{Config: map[string]string{"url": url}})
	if err != nil || resp.JSON200 == nil {
		t.Fatalf("enable connector: %v %s", err, resp.Body)
	}
}

func runSmokeConnector(ctx context.Context, t *testing.T, c *gen.ClientWithResponses) gen.ConnectorRun {
	t.Helper()
	return runConnectorFor(ctx, t, c, connectorDataset)
}

func runConnectorFor(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, datasetID string) gen.ConnectorRun {
	t.Helper()
	resp, err := c.RunConnectorWithResponse(ctx, connectorApp, datasetID)
	if err != nil || resp.JSON202 == nil || resp.JSON202.Status != gen.ConnectorRunStatusQueued {
		t.Fatalf("run connector: %v %s", err, resp.Body)
	}
	return waitForConnectorRun(ctx, t, c, resp.JSON202.RunId)
}

func waitForConnectorRun(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, runID string) gen.ConnectorRun {
	t.Helper()
	for {
		got, err := c.GetConnectorRunWithResponse(ctx, runID)
		if err != nil || got.JSON200 == nil {
			t.Fatalf("read connector run %s: %v", runID, err)
		}
		if s := got.JSON200.Status; s == gen.ConnectorRunStatusUploaded || s == gen.ConnectorRunStatusFailed {
			return *got.JSON200
		}
		select {
		case <-ctx.Done():
			t.Fatalf("connector run %s still %s", runID, got.JSON200.Status)
		case <-time.After(5 * time.Second):
		}
	}
}

func TestCSVURLConnectorBringsACSVToReady(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	c, api := newTokenClient(ctx, t), signInAPI(ctx, t)
	installed := installSmokeApp(ctx, t, c, connectorApp)
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitForAppStack(ctx, t, cloudformation.NewFromConfig(cfg), aws.ToString(installed.StackName))
	enableSmokeConnector(ctx, t, c, readCSVURL())
	t.Cleanup(func() {
		out, err := c.DisableConnectorWithResponse(context.Background(), connectorApp, connectorDataset)
		if err != nil || out.StatusCode() != http.StatusNoContent {
			t.Errorf("disable connector: %v", err)
		}
	})
	run := runSmokeConnector(ctx, t, c)
	if run.Status != gen.ConnectorRunStatusUploaded || run.Version < 1 {
		t.Fatalf("run %+v", run)
	}
	fetch := func(ctx context.Context) (gen.Dataset, error) { return api.FetchDataset(ctx, connectorDataset) }
	d, err := client.WaitForDataset(ctx, fetch, wallClock{}, client.WaitLimit)
	if err != nil || d.Status != gen.READY || d.Version != run.Version || d.RowCount != 3000 {
		t.Fatalf("dataset %+v err %v, want version %d READY with 3000 rows", d, err, run.Version)
	}
	enableSmokeConnector(ctx, t, c, strings.TrimSuffix(readCSVURL(), ".csv")+"-missing.csv")
	failed := runSmokeConnector(ctx, t, c)
	got, err := api.FetchDataset(ctx, connectorDataset)
	if err != nil || failed.Status != gen.ConnectorRunStatusFailed || got.Status != gen.FAILED || got.Connectors == nil || (*got.Connectors)[0].LastRun.Status != gen.ConnectorRunStatusFailed {
		t.Fatalf("failed run %+v dataset %+v err %v", failed, got, err)
	}
}
