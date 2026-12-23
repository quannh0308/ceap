package api

import (
	"context"
	"encoding/json"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/writeup"
)

const forecastJudgeOutput = `{"data":{"kind":"forecast","main":"rides","passed":true,"metrics":{
 "rides":{"passed":true,"method":"xgboost","bands":{"8-14":{"gain":0.152,"wape":0.21,"baselineWape":0.25},"1-7":{"gain":0.241,"wape":0.183,"baselineWape":0.24}}},
 "speed":{"passed":false,"method":"baseline","bands":{"1-7":{"gain":0.01,"wape":0.3,"baselineWape":0.3}}}}}}`

func forecastRecipe() map[string]any {
	r := repeatRecipe()
	r["recipeId"], r["purpose"] = "busy-zones", "forecast"
	r["unit"] = map[string]any{"kind": "zone_hour", "key": []any{"place", "day", "hour"}}
	return r
}

func TestTheBriefReadsTheLiveForecastsMeasuredErrorFromItsJudgeOutput(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	raw, _ := json.Marshal(forecastRecipe())
	r, err := mr.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.store.PutVersion(ctx, r, mr.Version{Version: 1, MadeBy: "you", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.PutModel(ctx, "busy-zones", mr.Model{Version: 1, RecipeVersion: 1, Ref: "m1", JudgeKey: "executions/t1/judge/output.json", Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: "busy-zones", Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "you"}); err != nil {
		t.Fatal(err)
	}
	g.s3.Objects["executions/t1/judge/output.json"] = forecastJudgeOutput
	var in writeup.Inputs
	g.s.addMeasured(ctx, "shop_orders", &in)
	if len(in.Measured) != 1 {
		t.Fatalf("%+v", in.Measured)
	}
	m := in.Measured[0]
	if m.Measure != "rides" || m.Unit != "zone-hour" || !m.Passed || len(m.Bands) != 2 || m.Bands[0] != (writeup.MeasuredBand{Days: "1-7", WAPE: 0.183, Gain: 0.241}) || m.Bands[1].Days != "8-14" {
		t.Fatalf("%+v", m)
	}
	if !g.s.measuredSince(ctx, "shop_orders", "2000-01-01T00:00:00Z") || g.s.measuredSince(ctx, "shop_orders", "2999-01-01T00:00:00Z") {
		t.Fatal("a brief older than the forecast's move is not written again, or a newer one is")
	}
	list, _ := g.s.ListRecipes(ctx, gen.ListRecipesRequestObject{Id: "shop_orders"})
	row := list.(gen.ListRecipes200JSONResponse).Recipes[0]
	if row.ChampionMetric == nil || *row.ChampionMetric != "off by 18.3% on rides, days 1-7" {
		t.Fatalf("%+v", row.ChampionMetric)
	}
}

func TestAJudgeThatIsNotAForecastAddsNoMeasuredFact(t *testing.T) {
	if _, _, ok := readForecastJudge([]byte(`{"data":{"kind":"classify","metrics":{"auc":0.8}}}`)); ok {
		t.Fatal("a classify judge read as a forecast")
	}
	if _, _, ok := readForecastJudge([]byte(`not json`)); ok {
		t.Fatal("a broken output read as a forecast")
	}
}
