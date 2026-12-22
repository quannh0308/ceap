package api

import (
	"context"
	"fmt"
	"log/slog"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/prove/portfolio"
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
func (s *Server) liveRecipes(ctx context.Context, reach access.Reach, rows []portfolio.Row) map[string][]liveRecipe {
	d := s.deps.Recipes
	out := map[string][]liveRecipe{}
	if d.Store == nil || s.deps.Home.Blobs == nil {
		return out
	}
	seen := map[string]bool{}
	for _, id := range s.recipeFamilies(ctx, reach, rows) {
		list, f, err := s.familyRecipes(ctx, d, id)
		if err != nil {
			continue
		}
		for _, sum := range list {
			if seen[sum.RecipeID] {
				continue
			}
			seen[sum.RecipeID] = true
			if lr, ok := liveOf1(ctx, d, sum); ok {
				lr.Family, lr.Title = id, plainTitle(f, sum.Title)
				out[id] = append(out[id], lr)
			}
		}
	}
	return out
}

// recipeFamilies are the families that may hold recipes: the learned families the reach can read, and the families of
// every row the list already holds, since a family with no learned outcome can still hold recipes.
func (s *Server) recipeFamilies(ctx context.Context, reach access.Reach, rows []portfolio.Row) []string {
	ids, err := s.readFamilies(ctx, reach, "list_models")
	if err != nil {
		ids = nil
	}
	for i := range rows {
		if f := rows[i].Family; f != "" && !slices.Contains(ids, f) {
			ids = append(ids, f)
		}
	}
	return ids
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

// recipeModelRows are the Models rows of live recipe models that no pack, first-model or program row lists already:
// one source of live models for every list, so a recipe's live model is never left off the portfolio.
func (s *Server) recipeModelRows(ctx context.Context, live map[string][]liveRecipe, listed []portfolio.Row) []portfolio.Row {
	var out []portfolio.Row
	for _, recipes := range live {
		for i := range recipes {
			lr := &recipes[i]
			if slices.ContainsFunc(listed, func(r portfolio.Row) bool { return r.Ref == lr.Ref }) {
				continue
			}
			out = append(out, s.recipeModelRow(ctx, lr))
		}
	}
	return out
}

func (s *Server) recipeModelRow(ctx context.Context, lr *liveRecipe) portfolio.Row {
	d := s.deps.Recipes
	var runs []gen.RecipeRun
	if stored, err := d.Store.Runs(ctx, lr.RecipeID, 10); err == nil {
		for i := range stored {
			runs = append(runs, recipeRunOf(stored[i], runWordsOf(lr.Recipe)))
		}
	}
	verdict := stateWords(lr.Recipe, liveOf(lr.Live), runs)
	if m := s.championMetric(ctx, d, lr.RecipeID, lr.Live.Champion.Version); m != "" {
		verdict = "Live model: " + m + ". " + verdict
	}
	health := portfolio.Health{State: "not_monitored", Reason: "No score run has checked this model on new data yet."}
	if line, ok := monitorLine(runs); ok {
		health = portfolio.Health{State: "healthy", Reason: line}
	}
	return portfolio.Row{Ref: lr.Ref, Name: lr.Title, Path: "learned", Family: lr.Family, Version: lr.Live.Champion.Version,
		Outcome: "It " + mr.Learns(lr.Recipe) + ".", Verdict: verdict, Decider: "model", Health: health,
		AtStake: portfolio.AtStake{Unit: mr.UnitPlural(lr.Recipe.Unit.Kind), Text: "not counted for a recipe yet"},
		Link:    "/data/" + lr.Family + "/recipes/" + lr.RecipeID}
}

// monitorLine is the newest passed monitor line of a recipe's score runs.
func monitorLine(runs []gen.RecipeRun) (string, bool) {
	for i := range runs {
		for j := range runs[i].Blocks {
			b := &runs[i].Blocks[j]
			if b.Block == mr.BlockMonitor && b.State == mr.RunPassed && b.Sentence != nil && *b.Sentence != "" {
				return *b.Sentence, true
			}
		}
	}
	return "", false
}
