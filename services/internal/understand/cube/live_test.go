//go:build live

package cube

import (
	"context"
	"encoding/json"
	"os"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// TestTellOnDev tells the story of a dev cube from a saved profile: CEAP_LIVE_DATASET names the testdata file,
// CEAP_LIVE_WORKGROUP and CEAP_LIVE_CATALOG the Athena place. It prints the story as JSON.
func TestTellOnDev(t *testing.T) {
	ctx := context.Background()
	cfg, err := config.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	q := readout.NewAthenaRunner(athena.NewFromConfig(cfg), os.Getenv("CEAP_LIVE_WORKGROUP"), os.Getenv("CEAP_LIVE_CATALOG"), dataset.SleepContext).WithWait(5 * time.Minute)
	tb := loadTable(t, os.Getenv("CEAP_LIVE_DATASET"))
	p, ok := BuildPlan(tb)
	if !ok {
		t.Fatal("no shape")
	}
	var st State
	if err := json.Unmarshal([]byte(os.Getenv("CEAP_LIVE_STATE")), &st); err != nil {
		t.Fatal(err)
	}
	story, err := Tell(ctx, q, p, st)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.MarshalIndent(story, "", " ")
	t.Log(string(out))
}
