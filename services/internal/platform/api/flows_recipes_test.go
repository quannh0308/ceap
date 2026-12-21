package api

import (
	"context"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func TestTheRecipeFlowsCarryTheLiveSchedulesThePausesAndTheRuns(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	if got := g.s.recipeFlows(ctx, "shop_orders"); len(got) != 1 || len(got[0].Schedules[mr.FlowScore]) != 0 || len(got[0].Runs) != 0 {
		t.Fatalf("before accept %+v", got)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: "shop-repeat", Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1}, By: "you"}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowTrain, RunID: "t1", RecipeVersion: 1, Mode: mr.ModeRun}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{RecipeVersion: 1}); err != nil {
		t.Fatal(err)
	}
	for range mr.FailsToPause {
		if _, err := g.store.CountFailure(ctx, "shop-repeat", mr.FlowTrain); err != nil {
			t.Fatal(err)
		}
	}
	got := g.s.recipeFlows(ctx, "shop_orders")
	if len(got) != 1 || got[0].Title != "Buyers who order again" || len(got[0].Runs) != 1 || !got[0].Paused[mr.FlowTrain] || got[0].Paused[mr.FlowScore] {
		t.Fatalf("after a run %+v", got)
	}
	if other := g.s.recipeFlows(ctx, "other"); len(other) != 0 {
		t.Fatalf("another family's recipes %+v", other)
	}
}
