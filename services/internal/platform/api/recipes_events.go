package api

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/models/recipeevents"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// RecipeEvents hands one event to the reactive lane and reads back what the lane did with it.
type RecipeEvents interface {
	PostEvent(ctx context.Context, family, recipeID string, e recipeevents.Event) (recipeevents.Result, error)
}

func (s *Server) PostRecipeEvent(ctx context.Context, req gen.PostRecipeEventRequestObject) (gen.PostRecipeEventResponseObject, error) {
	events := s.deps.Recipes.Events
	if events == nil {
		return gen.PostRecipeEvent501JSONResponse{NotImplementedJSONResponse: notBuilt("the reactive lane")}, nil
	}
	if req.Body == nil {
		return gen.PostRecipeEvent400JSONResponse{BadRequestJSONResponse: gen.BadRequestJSONResponse{Code: "bad_event", Message: "send one event", Details: []any{}}}, nil
	}
	e := recipeevents.Event{EventID: req.Body.EventId, UnitKey: req.Body.UnitKey}
	if req.Body.Record != nil {
		e.Record = *req.Body.Record
	}
	res, err := events.PostEvent(ctx, req.Id, req.Rid, e)
	switch {
	case errors.Is(err, recipeevents.ErrBadEvent):
		return gen.PostRecipeEvent400JSONResponse{BadRequestJSONResponse: gen.BadRequestJSONResponse{Code: "bad_event", Message: err.Error(), Details: []any{}}}, nil
	case errors.Is(err, recipeevents.ErrNotFound):
		return gen.PostRecipeEvent404JSONResponse{NotFoundJSONResponse: gen.NotFoundJSONResponse{Code: "not_found", Message: err.Error(), Details: []any{}}}, nil
	case err != nil:
		return nil, err
	}
	out := gen.PostRecipeEvent200JSONResponse{State: gen.RecipeEventResultState(res.State)}
	if res.Reason != "" {
		out.Reason = &res.Reason
	}
	return out, nil
}
