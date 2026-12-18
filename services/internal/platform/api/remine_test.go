package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestRemineShowsTheEstimateFirstThenMinesEachStaleFamilyOnce(t *testing.T) {
	deps, choices := newPaysimFixture()
	miner := &recordingMiner{}
	deps.Miner = miner
	deps.Catalog = &fakeCatalog{datasets: []dataset.Dataset{{ID: "paysim", Version: 1, Status: dataset.StatusReady, RowCount: 5000,
		Schema: dataset.Schema{Status: dataset.SchemaConfirmed}}}}
	code, body := serve(t, deps, http.MethodPost, "/families/remine", `{"dryRun":true}`)
	families, _ := body["families"].([]any)
	if code != http.StatusOK || len(families) != 1 || body["started"] != 0.0 || len(miner.ids) != 0 || body["totalUsd"].(float64) <= 0 {
		t.Fatalf("dry run %d %v, mined %v", code, body, miner.ids)
	}
	row := families[0].(map[string]any)
	if row["id"] != "paysim" || len(row["mined"].([]any)) != 0 || len(row["active"].([]any)) != 2 {
		t.Fatalf("row = %v", row)
	}
	if code, body = serve(t, deps, http.MethodPost, "/families/remine", `{"dryRun":false}`); code != http.StatusOK || body["started"] != 1.0 || len(miner.ids) != 1 {
		t.Fatalf("run %d %v, mined %v", code, body, miner.ids)
	}
	choices.items["paysim"] = store.PackChoice{Packs: []string{"general@1.0.0"}}
	st := deps.Questions.(*memQuestions).items["paysim"]
	st.Result.Packs = []string{"general@1.0.0"}
	deps.Questions.(*memQuestions).items["paysim"] = st
	if _, body = serve(t, deps, http.MethodPost, "/families/remine", `{"dryRun":true}`); len(body["families"].([]any)) != 0 {
		t.Fatalf("a family mined with the packs it reads is current: %v", body)
	}
}

type laterMiner struct {
	recordingMiner
	dry []bool
}

func (l *laterMiner) RemineLater(_ context.Context, dryRun bool) error {
	l.dry = append(l.dry, dryRun)
	return nil
}

func TestRemineRunsInTheBackgroundAndKeepsItsReport(t *testing.T) {
	deps, _ := newPaysimFixture()
	miner := &laterMiner{}
	deps.Miner, deps.Home.Blobs = miner, &memBlobs{items: map[string][]byte{}}
	deps.Catalog = &fakeCatalog{datasets: []dataset.Dataset{{ID: "paysim", Version: 1, Status: dataset.StatusReady, RowCount: 5000,
		Schema: dataset.Schema{Status: dataset.SchemaConfirmed}}}}
	code, body := serve(t, deps, http.MethodPost, "/families/remine", `{"dryRun":true}`)
	if code != http.StatusOK || body["state"] != "running" || len(miner.dry) != 1 || !miner.dry[0] {
		t.Fatalf("start %d %v %v", code, body, miner.dry)
	}
	if err := NewServer(config.Config{}, deps).RemineNow(context.Background(), RemineEvent{DryRun: true}); err != nil {
		t.Fatal(err)
	}
	_, body = serve(t, deps, http.MethodPost, "/families/remine", `{"dryRun":false}`)
	if len(body["families"].([]any)) != 1 || body["checkedAt"] == nil || len(miner.dry) != 2 || miner.dry[1] || len(miner.ids) != 0 {
		t.Fatalf("report %v dry %v mined %v", body, miner.dry, miner.ids)
	}
}
