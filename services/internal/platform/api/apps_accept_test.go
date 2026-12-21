package api

import (
	"context"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func (g recipeRig) accept(version int) error {
	_, err := g.s.AcceptRecipe(context.Background(), gen.AcceptRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeAccept{RecipeVersion: &version}})
	return err
}

func (g recipeRig) proposeCodeSelect(t *testing.T) int {
	t.Helper()
	source := gen.RecipeBlockProposalSource("code")
	app := gen.RecipeAppRef{App: "top-select", Sha256: strings.Repeat("ab", 32)}
	out, err := g.s.ProposeRecipeBlock(context.Background(), gen.ProposeRecipeBlockRequestObject{Id: "shop_orders", Rid: "shop-repeat", Block: "select",
		Body: &gen.RecipeBlockProposal{Source: &source, App: &app}})
	saved, _ := out.(gen.ProposeRecipeBlock200JSONResponse)
	if err != nil || !saved.Saved {
		t.Fatalf("%+v %v", out, err)
	}
	return *saved.Version
}

func TestADirectAcceptOfAnUnjudgedCodeBlockIsRefused(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	if err := g.accept(1); err != nil {
		t.Fatalf("a version with no code block: %v", err)
	}
	v := g.proposeCodeSelect(t)
	if err := g.accept(v); err == nil || !strings.Contains(err.Error(), "swaps in code for select") {
		t.Fatalf("an unjudged code select went live: %v", err)
	}
	if live, _ := g.store.GetLive(ctx, "shop-repeat"); live.RecipeVersion != 1 {
		t.Fatalf("live moved to %d", live.RecipeVersion)
	}
	proposed, _ := g.store.GetVersion(ctx, "shop-repeat", v)
	r, _ := proposed.Recipe()
	if err := g.store.PutVersion(ctx, r, mr.Version{Version: v + 1, MadeBy: "experiment r-1", MadeHow: madeByExperiment, From: 1}); err != nil {
		t.Fatal(err)
	}
	if err := g.accept(v + 1); err != nil {
		t.Fatalf("the version an experiment promoted: %v", err)
	}
	r.Title = "Buyers who order again, renamed"
	if err := g.store.PutVersion(ctx, r, mr.Version{Version: v + 2, MadeBy: "owner", MadeHow: "person", From: v + 1}); err != nil {
		t.Fatal(err)
	}
	if err := g.accept(v + 2); err != nil {
		t.Fatalf("a version with the live code block as it is: %v", err)
	}
}

func TestACodeSendGoesLiveOnlyWhenAPersonApprovesItsLists(t *testing.T) {
	code := mr.Block{Source: mr.SourceCode, Version: 2, App: &mr.AppRef{App: "zone-note", SHA256: strings.Repeat("ab", 32)}}
	current := mr.Recipe{Approve: mr.ApproveAcceptedVersion, Blocks: map[string]mr.Block{mr.BlockSend: {Source: mr.SourceDefault, Version: 1}}}
	proposed := current
	proposed.Blocks = map[string]mr.Block{mr.BlockSend: code}
	if _, err := unjudgedCode(proposed, current, 2); err == nil || !strings.Contains(err.Error(), "first_run or every_run") {
		t.Fatalf("a code send went live with no person reading its messages: %v", err)
	}
	proposed.Approve = mr.ApproveFirstRun
	if changed, err := unjudgedCode(proposed, current, 2); err != nil || len(changed) != 0 {
		t.Fatalf("%v %v", changed, err)
	}
	proposed.Blocks = map[string]mr.Block{mr.BlockSend: code, mr.BlockScore: code}
	if changed, _ := unjudgedCode(proposed, current, 2); len(changed) != 1 || changed[0] != mr.BlockScore {
		t.Fatalf("a code score beside a code send skipped its experiment: %v", changed)
	}
}
