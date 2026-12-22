package api

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"unicode"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

const writeCheckPrefix = "write-"

// checkWrites is CEAP's own check of every owner action a family page offers: a press that fails on CEAP's side is
// recorded under the family, where its Quality page shows it as an issue, and the next press that works clears it.
func (s *Server) checkWrites(f gen.StrictHandlerFunc, operationID string) gen.StrictHandlerFunc {
	return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
		resp, err := f(ctx, w, r, request)
		family := pathFamily(r.URL.Path)
		store := s.deps.Recipes.Store
		if r.Method == http.MethodGet || family == "" || store == nil {
			return resp, err
		}
		id := writeCheckPrefix + operationID
		status := http.StatusOK
		if err != nil {
			status, _ = MapError(err)
		}
		var werr error
		if status >= http.StatusInternalServerError {
			hit := fmt.Sprintf("Pressing %s failed on CEAP's side (%d) at %s UTC.", actionWords(operationID), status, s.deps.Now().UTC().Format("2 Jan 15:04"))
			werr = store.PutPageCheck(ctx, family, mr.PageCheck{RecipeID: id, Title: actionWords(operationID), Hits: []string{hit}, At: s.deps.Now().UTC(), Kind: "write"})
		} else if status < http.StatusBadRequest {
			werr = store.DeletePageCheck(ctx, family, id)
		}
		if werr != nil {
			slog.WarnContext(ctx, "write check not recorded", "operation", operationID, "error", werr)
		}
		return resp, err
	}
}

// actionWords says an operation id the way a page names its button: hideRecipe reads "hide recipe".
func actionWords(operationID string) string {
	var b strings.Builder
	for i, r := range operationID {
		if unicode.IsUpper(r) && i > 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(unicode.ToLower(r))
	}
	return `"` + b.String() + `"`
}
