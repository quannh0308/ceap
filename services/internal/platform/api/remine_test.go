package api

import (
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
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
