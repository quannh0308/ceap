package api

import (
	"context"
	"errors"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/models/recipelists"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

func TestTheListsRouteReadsCountsOnly(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	if out, err := g.s.GetRecipeLists(ctx, gen.GetRecipeListsRequestObject{Id: "shop_orders", Rid: "shop-repeat"}); err != nil {
		t.Fatal(err)
	} else if _, ok := out.(gen.GetRecipeLists501JSONResponse); !ok {
		t.Fatalf("a stage with no list store answered %T", out)
	}
	lists := recipelists.New(recipetest.NewDB(), "state")
	d := g.s.deps.Recipes
	d.Lists = lists
	g.s = NewServer(config.Config{}, withRecipes(g.s.deps, d))
	for _, l := range []recipelists.List{
		{RecipeID: "shop-repeat", ListDate: "2026-12-20", RunID: "r1", Treated: 400, Holdout: 100, Sent: 390, SendState: "sent", Measure: "measuring, 1 of 90 days", WrittenAt: time.Now()},
		{RecipeID: "shop-repeat", ListDate: "2026-12-21", RunID: "r2", Treated: 400, Holdout: 100, SendState: "waiting", WrittenAt: time.Now()},
	} {
		if err := lists.Put(ctx, l); err != nil {
			t.Fatal(err)
		}
	}
	out, err := g.s.GetRecipeLists(ctx, gen.GetRecipeListsRequestObject{Id: "shop_orders", Rid: "shop-repeat"})
	got, ok := out.(gen.GetRecipeLists200JSONResponse)
	if err != nil || !ok || len(got.Lists) != 2 || got.Lists[0].RunId != "r2" || *got.Lists[0].Measure != "waiting for your approval" || *got.Lists[1].Sent != 390 {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := g.s.GetRecipeLists(ctx, gen.GetRecipeListsRequestObject{Id: "other_family", Rid: "shop-repeat"}); !errors.Is(err, mr.ErrNotFound) {
		t.Fatalf("another family read the lists: %v", err)
	}
}

func withRecipes(d Deps, r RecipeDeps) Deps {
	d.Recipes = r
	return d
}
