package api

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// recipeRoute is the family and recipe a /families/{id}/recipes/{rid} path names, or "" and "" for any other path.
func recipeRoute(path string) (family, recipe string) {
	parts := strings.Split(strings.Trim(path, "/"), "/")
	if len(parts) >= 4 && parts[0] == "families" && parts[2] == "recipes" {
		return parts[1], parts[3]
	}
	return "", ""
}

// checkRecipeFamily answers a /families/{id}/recipes/{rid} route only when the recipe is in that family's recipe
// list, by the list's own rule (inFamily); outside it the answer is a plain not found.
func (s *Server) checkRecipeFamily(f gen.StrictHandlerFunc, _ string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		family, recipe := recipeRoute(r.URL.Path)
		if recipe != "" && !s.recipeInFamily(ctx, family, recipe) {
			return nil, fmt.Errorf("recipe %s in %s: %w", recipe, family, mr.ErrNotFound)
		}
		return f(ctx, w, r, request)
	}
}

// recipeInFamily is whether a stored recipe belongs to the family's list. A recipe that is not stored is left to the
// route, which says so in its own words.
func (s *Server) recipeInFamily(ctx context.Context, family, recipe string) bool {
	store := s.deps.Recipes.Store
	if store == nil {
		return true
	}
	v, err := store.GetVersion(ctx, recipe, 1)
	if err != nil {
		return true
	}
	r, err := v.Recipe()
	if err != nil {
		return true
	}
	return inFamily(s.recipeFamily(ctx, family), r.Family)
}
