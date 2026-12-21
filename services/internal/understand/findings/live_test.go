//go:build live

package findings

import (
	"context"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// TestChangesQueriesRunOnAthena runs the changes page and output queries of one dev run: CEAP_LIVE_WORKGROUP and
// CEAP_LIVE_CATALOG name the Athena place, CEAP_LIVE_DATASET, CEAP_LIVE_VERSION and CEAP_LIVE_RUN the run to read.
func TestChangesQueriesRunOnAthena(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	q := readout.NewAthenaRunner(athena.NewFromConfig(cfg), os.Getenv("CEAP_LIVE_WORKGROUP"), os.Getenv("CEAP_LIVE_CATALOG"), dataset.SleepContext).WithWait(5 * time.Minute)
	v, err := strconv.Atoi(os.Getenv("CEAP_LIVE_VERSION"))
	if err != nil {
		t.Fatal(err)
	}
	ds, run := os.Getenv("CEAP_LIVE_DATASET"), os.Getenv("CEAP_LIVE_RUN")
	for _, sql := range []string{PageSQL(ds, v, Changes, run), outputSQL(ds, v, Run{Finder: Changes, RunID: run})} {
		rows, err := q.RunQuery(ctx, sql, nil)
		if err != nil {
			t.Fatalf("%v: %s", err, sql)
		}
		if len(rows) == 0 {
			t.Fatalf("no rows for run %s: %s", run, sql)
		}
		t.Logf("%d rows: %v", len(rows), rows[0])
	}
}
