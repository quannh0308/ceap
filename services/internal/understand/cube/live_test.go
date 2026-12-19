//go:build live

package cube

import (
	"context"
	"encoding/json"
	"os"
	"strconv"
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
	story, err := Tell(ctx, q, p, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.MarshalIndent(story, "", " ")
	t.Log(string(out))
}

// TestAskOnDev asks the questions of a dev cube for CEAP_LIVE_ROLE and writes them as JSON to CEAP_LIVE_OUT.
func TestAskOnDev(t *testing.T) {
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
	if v, err := strconv.Atoi(os.Getenv("CEAP_LIVE_VERSION")); err == nil {
		p.Version = v
	}
	qs, err := Engine(ctx, q, Ask{Plan: p, State: st, Role: os.Getenv("CEAP_LIVE_ROLE"), Hidden: HiddenColumns(tb)})
	if err != nil {
		t.Fatal(err)
	}
	out, _ := json.MarshalIndent(qs, "", " ")
	if err := os.WriteFile(os.Getenv("CEAP_LIVE_OUT"), out, 0o600); err != nil {
		t.Fatal(err)
	}
}
