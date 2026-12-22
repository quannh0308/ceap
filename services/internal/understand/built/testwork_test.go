package built

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

func TestTestWorkTablesLeaveTheBriefAndARecipeScoreTablePutsItsModelInUse(t *testing.T) {
	ids := []string{"online_retail_full"}
	nouns := func(string) Nouns { return Nouns{Row: "order line", Entity: "customer"} }
	names := []string{
		"ds_online_retail_full", "ds_online_retail_full__feat_retail_repeat_buyers", "ds_online_retail_full__feat_s50r_reactive",
		"ds_online_retail_full__feat_s50t_retail_returns", "score_online_retail_full_recipe_retail_repeat_buyers",
		"score_online_retail_full_recipe_s50s_route",
	}
	var own []Table
	for _, n := range names {
		if testTable(n) {
			continue
		}
		tb, err := Read(n, ids, nouns)
		if err != nil {
			t.Fatal(err)
		}
		own = append(own, tb)
	}
	counts := tableCounts(own)
	var models []writeup.Count
	for _, c := range counts {
		if c.Kind == CountModels {
			models = append(models, c)
		}
	}
	if len(own) != 3 || len(models) != 1 || models[0].Words != "buyers model" {
		t.Fatalf("own %d tables, models %+v", len(own), models)
	}
}
