package api

import (
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func blockStates(blocks []gen.RecipeBlockState) map[string]string {
	out := map[string]string{}
	for _, b := range blocks {
		out[b.Block] = b.State
	}
	return out
}

func TestAFinderRunReadsAsALearnRunOfItsRecipe(t *testing.T) {
	f := home.Family{ID: "tlc_yellow"}
	passed := finderRecipeRun(f, findings.Anomalies, findings.Run{Version: 2, RunID: "r1", Rows: 1234, At: "2026-12-21T10:00:00Z", State: "succeeded",
		Judge: &findings.Judge{Name: "precision", Value: 0.9, Bar: 0.5, Passed: true}}, 1)
	got := blockStates(passed.Blocks)
	if passed.State != mr.RunPassed || passed.Flow != mr.FlowTrain || passed.StartedAt == nil || got[mr.BlockTrain] != mr.RunPassed || got[mr.BlockJudge] != mr.RunPassed ||
		got[mr.BlockAccept] != mr.RunPassed || got[mr.BlockTarget] != "skipped" || *passed.Blocks[3].Sentence != "Found the unusual rows: 1,234 rows." {
		t.Fatalf("%+v", passed)
	}
	failed := finderRecipeRun(f, findings.Anomalies, findings.Run{Version: 2, RunID: "r2", State: "succeeded", Judge: &findings.Judge{Name: "precision", Value: 0.1, Bar: 0.5}}, 1)
	if failed.State != mr.RunFailed || failed.Error == nil || blockStates(failed.Blocks)[mr.BlockJudge] != mr.RunFailed {
		t.Fatalf("%+v", failed)
	}
	skipped := finderRecipeRun(f, findings.Forecast, findings.Run{Version: 2, RunID: "r3", State: "skipped", Skip: "the data ends before a week"}, 1)
	if skipped.State != mr.RunPassed || blockStates(skipped.Blocks)[mr.BlockTrain] != "skipped" || *skipped.Blocks[3].Sentence != "the data ends before a week" {
		t.Fatalf("%+v", skipped)
	}
}

func TestOnlyAFinderRecipeNamesAFinder(t *testing.T) {
	finder := mr.Recipe{Blocks: map[string]mr.Block{mr.BlockTrain: {Settings: []byte(`{"model":"anomalies@tlc_yellow"}`)}}}
	if name, ds, ok := finderOf(finder); !ok || name != "anomalies" || ds != "tlc_yellow" {
		t.Fatal(name, ds, ok)
	}
	if _, _, ok := finderOf(mr.Recipe{Blocks: map[string]mr.Block{mr.BlockTrain: {Settings: []byte(`{"model":"xgboost"}`)}}}); ok {
		t.Fatal("a model recipe reads as a finder")
	}
}
