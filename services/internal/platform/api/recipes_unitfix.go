package api

import (
	"context"
	"log/slog"
)

// correctUnits gives every recipe of a family whose CEAP-made newest version keeps a unit kind its key no longer
// names a new version with the kind the key names, by the recipe page check's own rule.
func (s *Server) correctUnits(ctx context.Context, family string) {
	d, err := s.recipes()
	if err != nil {
		return
	}
	list, f, err := s.familyRecipes(ctx, d, family)
	if err != nil {
		slog.WarnContext(ctx, "reading the recipes for their units failed", "family", family, "error", err)
		return
	}
	units := factsOf(f).Units
	for _, r := range list {
		fix, err := d.Store.CorrectUnit(ctx, r.RecipeID, units)
		switch {
		case err != nil:
			slog.WarnContext(ctx, "correcting a recipe unit failed", "family", family, "recipe", r.RecipeID, "error", err)
		case fix.To > 0:
			slog.InfoContext(ctx, "recipe unit corrected", "family", family, "recipe", r.RecipeID, "from", fix.From, "to", fix.To, "kind", fix.Kind, "moved", fix.Moved)
		case fix.Kept != "":
			slog.InfoContext(ctx, "recipe unit kept", "family", family, "recipe", r.RecipeID, "why", fix.Kept)
		}
	}
}
