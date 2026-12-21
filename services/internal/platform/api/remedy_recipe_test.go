package api

import (
	"context"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
)

func ownedRemedyRig(t *testing.T) (recipeRig, *memRemedy, string) {
	t.Helper()
	g := newRecipeRig()
	rem := newMemRemedy()
	g.s.deps.Health = HealthDeps{Store: newMemHealth(), Remedy: rem}
	ctx := context.Background()
	id := mr.Slug(lowRef)
	r := mr.Recipe{Schema: 1, RecipeID: id, Family: "shop_orders", Table: "shop_orders", Purpose: mr.PurposeClassify, Remedy: mr.RemedyPropose}
	if err := g.store.PutVersion(ctx, r, mr.Version{Version: 1, MadeBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	if err := g.store.PutModel(ctx, id, mr.Model{Version: 1, RecipeVersion: 1, Ref: lowRef, Path: "models/x/1/", Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: id, Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	return g, rem, id
}

func TestTheRemedyLadderMovesARecipePointerAndStartsItsTrainFlow(t *testing.T) {
	g, rem, id := ownedRemedyRig(t)
	ctx := context.Background()
	if _, ok := g.s.recipeOwner(ctx, "review-writer@shop_orders"); ok {
		t.Fatal("a model with no recipe keeps the old remedy path")
	}
	owned, ok := g.s.recipeOwner(ctx, lowRef)
	if !ok || owned.recipe.RecipeID != id {
		t.Fatalf("owner %+v %v", owned, ok)
	}
	if err := g.s.recipeMove(ctx, owned, remedy.Recalibrate, "CEAP", "a new calibration map"); err != nil {
		t.Fatal(err)
	}
	if live, _ := g.store.GetLive(ctx, id); live.Champion.Version != 2 || live.RecipeVersion != 1 {
		t.Fatalf("recalibrate is a model-only auto-promotion: %+v", live)
	}
	if err := g.s.recipeMove(ctx, owned, remedy.Retune, "CEAP", "a new risk cut"); err != nil {
		t.Fatal(err)
	}
	moves, _ := g.store.Moves(ctx, id, 0)
	if live, _ := g.store.GetLive(ctx, id); live.RecipeVersion != 2 || moves[0].Kind != mr.MoveAccept || moves[1].Kind != mr.MoveAutoPromote {
		t.Fatalf("retune is a new recipe version accepted by the rule: %+v %+v", live, moves)
	}
	owned, _ = g.s.recipeOwner(ctx, lowRef)
	if err := g.s.recipeRetrain(ctx, remedy.Facts{Ref: lowRef}, owned); err != nil {
		t.Fatal(err)
	}
	if len(g.flows.started) != 1 || g.flows.started[0].Flow != mr.FlowTrain || g.flows.started[0].RecipeVersion != 2 {
		t.Fatalf("retrain starts the train flow on the live version: %+v", g.flows.started)
	}
	events := rem.events[lowRef]
	if len(events) != 1 || events[0].Rung != remedy.Retrain || !strings.Contains(events[0].Text, "started train run") {
		t.Fatalf("events %+v", events)
	}
	if err := g.s.recipeMove(ctx, owned, remedy.RuleDecides, "CEAP", "x"); err != nil {
		t.Fatal(err)
	}
}
