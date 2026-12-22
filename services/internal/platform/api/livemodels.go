package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// liveRecipe is one live model pointer a recipe holds: the recipe, its live versions and the model ref a list names it by.
type liveRecipe struct {
	Family, RecipeID, Title, Purpose, Ref string
	Live                                  mr.Live
	Recipe                                mr.Recipe
}

// recipeModelRef is the ref a recipe's live model is listed by: the pack model it trains when it names one, or the
// recipe itself.
func recipeModelRef(r mr.Recipe) string {
	if t, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain)); t.Model != "" {
		return t.Model
	}
	return "recipe:" + r.RecipeID
}

// liveRecipes are the live model pointers of every recipe in the families the reach can read; test and hidden recipes
// and finder recipes are left out, as every list folds them.
func (s *Server) liveRecipes(ctx context.Context, reach access.Reach) map[string][]liveRecipe {
	d := s.deps.Recipes
	out := map[string][]liveRecipe{}
	if d.Store == nil || s.deps.Home.Blobs == nil {
		return out
	}
	families, err := s.readFamilies(ctx, reach, "list_models")
	if err != nil {
		return out
	}
	for _, id := range families {
		list, f, err := s.familyRecipes(ctx, d, id)
		if err != nil {
			continue
		}
		for _, sum := range list {
			if lr, ok := liveOf1(ctx, d, sum); ok {
				lr.Family, lr.Title = id, plainTitle(f, sum.Title)
				out[id] = append(out[id], lr)
			}
		}
	}
	return out
}

// liveOf1 is the live model pointer of one listed recipe, or false for a test, hidden or finder recipe or one with no
// live model.
func liveOf1(ctx context.Context, d RecipeDeps, sum mr.Summary) (liveRecipe, bool) {
	if sum.Hidden || isTestRecipe(sum.RecipeID, sum.Title) {
		return liveRecipe{}, false
	}
	live, err := d.Store.GetLive(ctx, sum.RecipeID)
	if err != nil || live.Champion.Version == 0 {
		return liveRecipe{}, false
	}
	v, err := d.Store.GetVersion(ctx, sum.RecipeID, live.RecipeVersion)
	if err != nil {
		return liveRecipe{}, false
	}
	r, err := v.Recipe()
	if _, _, finder := finderOf(r); err != nil || finder {
		return liveRecipe{}, false
	}
	return liveRecipe{RecipeID: sum.RecipeID, Purpose: sum.Purpose, Ref: recipeModelRef(r), Live: live, Recipe: r}, true
}

// checkModelsSurface is CEAP's own check of the Models list it is about to serve: every live model pointer of a
// recipe must be on it. A recipe whose live model is missing is recorded under its family, where the Quality page
// shows it, and a list that holds it again clears it.
func (s *Server) checkModelsSurface(ctx context.Context, live map[string][]liveRecipe, rows []gen.ModelRow) {
	store := s.deps.Recipes.Store
	if store == nil {
		return
	}
	for family, recipes := range live {
		for i := range recipes {
			lr := &recipes[i]
			id := "models-" + lr.RecipeID
			listed := slices.ContainsFunc(rows, func(m gen.ModelRow) bool { return m.Ref == lr.Ref })
			var err error
			if listed {
				err = store.DeletePageCheck(ctx, family, id)
			} else {
				hit := fmt.Sprintf("the Models list does not show the live model %d of the recipe %q, so its verdict and health are not on any model list.", lr.Live.Champion.Version, lr.Title)
				err = store.PutPageCheck(ctx, family, mr.PageCheck{RecipeID: id, Title: "Models", Hits: []string{hit}, At: s.deps.Now().UTC(), Kind: "surface"})
			}
			if err != nil {
				slog.WarnContext(ctx, "models check not recorded", "recipe", lr.RecipeID, "error", err)
			}
		}
	}
}
