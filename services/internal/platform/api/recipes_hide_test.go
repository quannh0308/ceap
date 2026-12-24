package api

import (
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func listRows(t *testing.T, g recipeRig) map[string]gen.RecipeSummary {
	t.Helper()
	out, err := g.s.ListRecipes(context.Background(), gen.ListRecipesRequestObject{Id: "shop_orders"})
	if err != nil {
		t.Fatal(err)
	}
	rows := map[string]gen.RecipeSummary{}
	list := out.(gen.ListRecipes200JSONResponse).Recipes
	for i := range list {
		rows[list[i].RecipeId] = list[i]
	}
	return rows
}

func TestARecipeIsHiddenAndShownAgainAndATwinIsMarked(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	twin := repeatRecipe()
	twin["recipeId"] = "shop-repeat-2"
	recipe := gen.ModelRecipeJson(twin)
	if _, err := g.s.CreateRecipe(ctx, gen.CreateRecipeRequestObject{Id: "shop_orders", Body: &gen.RecipeCreate{Recipe: &recipe}}); err != nil {
		t.Fatal(err)
	}
	rows := listRows(t, g)
	if d := rows["shop-repeat-2"].DuplicateOf; d == nil || *d != "shop-repeat" || rows["shop-repeat"].DuplicateOf != nil || rows["shop-repeat"].Hidden != nil {
		t.Fatalf("twin %+v", rows)
	}
	if h := rows["shop-repeat-2"]; h.Hidden == nil || !*h.Hidden || h.HiddenWhy == nil || !strings.HasPrefix(*h.HiddenWhy, "Same title and purpose") {
		t.Fatalf("a twin is not folded away by default %+v", h)
	}
	out, err := g.s.HideRecipe(ctx, gen.HideRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat-2", Body: &gen.RecipeHide{Hidden: true}})
	if err != nil || !out.(gen.HideRecipe200JSONResponse).Hidden {
		t.Fatalf("%+v %v", out, err)
	}
	rows = listRows(t, g)
	if h := rows["shop-repeat-2"]; h.Hidden == nil || !*h.Hidden || h.HiddenWhy == nil || *h.HiddenWhy != "You hid it." || h.DuplicateOf != nil {
		t.Fatalf("hidden %+v", h)
	}
	if _, err := g.s.HideRecipe(ctx, gen.HideRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat-2", Body: &gen.RecipeHide{Hidden: false}}); err != nil {
		t.Fatal(err)
	}
	if h := listRows(t, g)["shop-repeat-2"]; h.HiddenWhy == nil || !strings.HasPrefix(*h.HiddenWhy, "Same title and purpose") {
		t.Fatalf("shown again, a twin folds away as a twin %+v", h)
	}
	if _, err := g.s.HideRecipe(ctx, gen.HideRecipeRequestObject{Id: "shop_orders", Rid: "no-such", Body: &gen.RecipeHide{Hidden: true}}); err == nil {
		t.Fatal("hid a recipe that does not exist")
	}
}

func TestAClassifyJudgeWithVerdictFieldsStillGivesItsAUC(t *testing.T) {
	got := metricLine(numbersOf(map[string]any{"auc": 0.7918, "passed": true, "failed": []any{}, "rare": false}))
	if got != "AUC 0.792" {
		t.Fatalf("%q", got)
	}
}
