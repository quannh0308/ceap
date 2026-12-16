//go:build smoke

package smoke

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const fullDataset = "online_retail_queue"

func TestCSVURLConnectorPullsTheFullFileThroughTheQueue(t *testing.T) {
	url, rows := os.Getenv("CEAP_SMOKE_FULL_CSV_URL"), os.Getenv("CEAP_SMOKE_FULL_ROWS")
	if url == "" || rows == "" {
		t.Skip("set CEAP_SMOKE_FULL_CSV_URL and CEAP_SMOKE_FULL_ROWS to pull the full file")
	}
	want, err := strconv.ParseInt(rows, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 40*time.Minute)
	defer cancel()
	c, api := newTokenClient(ctx, t), signInAPI(ctx, t)
	installed := installSmokeApp(ctx, t, c, connectorApp)
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	waitForAppStack(ctx, t, cloudformation.NewFromConfig(cfg), aws.ToString(installed.StackName))
	enableConnectorFor(ctx, t, c, fullDataset, url)
	t.Cleanup(func() { _, _ = c.DisableConnectorWithResponse(context.Background(), connectorApp, fullDataset) })
	start := time.Now()
	run := runConnectorFor(ctx, t, c, fullDataset)
	t.Logf("connector run %s %s version %d after %s", run.RunId, run.Status, run.Version, time.Since(start).Round(time.Second))
	if run.Status != gen.ConnectorRunStatusUploaded {
		t.Fatalf("run %+v", run)
	}
	fetch := func(ctx context.Context) (gen.Dataset, error) { return api.FetchDataset(ctx, fullDataset) }
	d, err := client.WaitForDataset(ctx, fetch, wallClock{}, 30*time.Minute)
	t.Logf("dataset %s version %d %s with %d rows after %s", d.Id, d.Version, d.Status, d.RowCount, time.Since(start).Round(time.Second))
	if err != nil || d.Status != gen.READY || d.Version != run.Version || d.RowCount != want {
		t.Fatalf("dataset %+v err %v, want version %d READY with %d rows", d, err, run.Version, want)
	}
}
