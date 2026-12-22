package api

import (
	"context"
	"errors"
	"fmt"
	"time"

	openapi_types "github.com/oapi-codegen/runtime/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// GetRecipeLists reads a recipe's dated target lists as counts, with their send state and measure; it never reads
// the unit keys.
func (s *Server) GetRecipeLists(ctx context.Context, req gen.GetRecipeListsRequestObject) (gen.GetRecipeListsResponseObject, error) {
	d, err := s.recipes()
	if err != nil {
		return nil, err
	}
	if d.Lists == nil {
		return gen.GetRecipeLists501JSONResponse{NotImplementedJSONResponse: notBuilt("the target lists")}, nil
	}
	versions, err := d.Store.Versions(ctx, req.Rid)
	if err != nil || len(versions) == 0 {
		return nil, errors.Join(err, fmt.Errorf("recipe %s: %w", req.Rid, mr.ErrNotFound))
	}
	r, err := versions[0].Recipe()
	if err != nil || !inFamily(s.recipeFamily(ctx, req.Id), r.Family) {
		return nil, errors.Join(err, fmt.Errorf("recipe %s of %s: %w", req.Rid, req.Id, mr.ErrNotFound))
	}
	lists, err := d.Lists.Lists(ctx, req.Rid)
	if err != nil {
		return nil, err
	}
	out := gen.RecipeLists{Lists: []gen.RecipeListRow{}}
	for j := range lists {
		l := lists[j]
		day, err := time.Parse(time.DateOnly, l.ListDate)
		if err != nil {
			continue
		}
		treated, holdout, sent, _ := l.Counts()
		row := gen.RecipeListRow{ListDate: openapi_types.Date{Time: day}, RunId: l.RunID, Treated: treated, Holdout: holdout, Sent: &sent, Practice: &l.Practice}
		if words := listMeasure(l.Measure, l.SendState); words != "" {
			row.Measure = &words
		}
		out.Lists = append(out.Lists, row)
	}
	return gen.GetRecipeLists200JSONResponse(out), nil
}

func listMeasure(measure, state string) string {
	if measure != "" {
		return measure
	}
	switch state {
	case "waiting":
		return "waiting for your approval"
	case "practice":
		return "practice: nothing was sent"
	}
	return ""
}

// GetRecipeList reads one dated target list with its units in words.
func (s *Server) GetRecipeList(ctx context.Context, req gen.GetRecipeListRequestObject) (gen.GetRecipeListResponseObject, error) {
	return gen.GetRecipeList501JSONResponse{NotImplementedJSONResponse: notBuilt("one target list")}, nil
}
