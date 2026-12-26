package api

import (
	"context"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestTheRecipeListNamesUnitChampionErrorAndListSize(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	if err := g.store.PutModel(ctx, "shop-repeat", mr.Model{Version: 2, RecipeVersion: 1, Ref: "m2", JudgeKey: "executions/r1/judge/output.json", Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: "shop-repeat", Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 2}, By: "you"}); err != nil {
		t.Fatal(err)
	}
	g.s3.Objects["executions/r1/judge/output.json"] = `{"data":{"metrics":{"wape":0.183},"passed":true}}`
	for i, out := range []int64{40, 50} {
		in := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowScore, RunID: []string{"old", "new"}[i], RecipeVersion: 1, Mode: mr.ModeRun}
		if _, err := g.store.StartRun(ctx, in, mr.Pointer{RecipeVersion: 1, ModelVersion: 2}); err != nil {
			t.Fatal(err)
		}
		if err := g.store.SetBlock(ctx, in, mr.BlockArm, mr.BlockState{State: "passed", Out: out}); err != nil {
			t.Fatal(err)
		}
	}
	list, err := g.s.ListRecipes(ctx, gen.ListRecipesRequestObject{Id: "shop_orders"})
	row := list.(gen.ListRecipes200JSONResponse).Recipes[0]
	if err != nil || row.UnitKind == nil || *row.UnitKind != mr.UnitCustomer {
		t.Fatalf("the row must carry its unit kind: %+v %v", row.UnitKind, err)
	}
	if err != nil || row.Unit == nil || *row.Unit != "customers" || row.ChampionMetric == nil || *row.ChampionMetric != "off by 18.3%" || row.LastListSize == nil || *row.LastListSize != 50 {
		t.Fatalf("%+v %v", row, err)
	}
}

func TestLastListSizeSkipsSingleBlockAndTrainRuns(t *testing.T) {
	now := time.Now()
	runs := []mr.Run{
		{Flow: mr.FlowTrain, StartedAt: now, Blocks: map[string]mr.BlockState{}},
		{Flow: mr.FlowScore, StartedAt: now.Add(-time.Minute), Input: mr.FlowInput{Mode: mr.ModeSingle}, Blocks: map[string]mr.BlockState{mr.BlockSelect: {State: "passed", Out: 3}}},
		{Flow: mr.FlowScore, StartedAt: now.Add(-time.Hour), Blocks: map[string]mr.BlockState{mr.BlockSelect: {State: "passed", Out: 9}}},
	}
	if n, ok := lastListSize(runs); !ok || n != 9 {
		t.Fatalf("%d %v", n, ok)
	}
	if metricLine(map[string]float64{"auc": 0.8123}) != "AUC 0.812" || metricLine(nil) != "" {
		t.Fatal("metric line")
	}
}
