package api

import (
	"context"
	"fmt"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/remedy"
)

type ownedModel struct {
	deps   RecipeDeps
	recipe mr.Recipe
	live   mr.Live
}

// recipeOwner finds the recipe whose live pointer owns a model ref; a model with no recipe keeps the old remedy path.
func (s *Server) recipeOwner(ctx context.Context, ref string) (ownedModel, bool) {
	d, err := s.recipes()
	if err != nil {
		return ownedModel{}, false
	}
	for _, id := range []string{ref, mr.Slug(ref)} {
		live, err := d.Store.GetLive(ctx, id)
		if err != nil {
			continue
		}
		v, err := d.Store.GetVersion(ctx, id, live.RecipeVersion)
		if err != nil {
			continue
		}
		r, err := v.Recipe()
		if err == nil && (live.Champion.Ref == ref || r.RecipeID == ref) {
			return ownedModel{deps: d, recipe: r, live: live}, true
		}
	}
	return ownedModel{}, false
}

func (s *Server) recipeRetrain(ctx context.Context, f remedy.Facts, o ownedModel) error {
	in := mr.FlowInput{RecipeID: o.recipe.RecipeID, Flow: mr.FlowTrain, RecipeVersion: o.live.RecipeVersion, Mode: mr.ModeRun, Trigger: mr.TriggerManual}
	run, err := s.startRun(ctx, o.deps, in)
	if err != nil {
		return err
	}
	text := fmt.Sprintf("Rung %d, %s: CEAP started train run %s on recipe version %d; a pass waits for Accept or auto-promotes an accepted version.",
		remedy.Retrain, remedy.Names[remedy.Retrain], run.RunId, o.live.RecipeVersion)
	return s.noteRung(ctx, f, remedy.Retrain, "started", text)
}

// recipeMove records an applied override of a recipe's model as a pointer move: a new calibration is a model-only
// auto-promotion, a new cut is a new recipe version accepted by the rule.
func (s *Server) recipeMove(ctx context.Context, o ownedModel, rung int, who, text string) error {
	switch rung {
	case remedy.Recalibrate:
		_, err := o.deps.Store.Recalibrate(ctx, o.recipe.RecipeID, who, text)
		return err
	case remedy.Retune:
		_, err := o.deps.Store.ApplyRemedy(ctx, o.recipe, mr.RemedyAuto, who, text)
		return err
	}
	return nil
}
