package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func (s *Server) GetFamilyNav(ctx context.Context, req gen.GetFamilyNavRequestObject) (gen.GetFamilyNavResponseObject, error) {
	return gen.GetFamilyNav200JSONResponse{Id: req.Id}, nil
}

func (s *Server) ListFinderStates(ctx context.Context, req gen.ListFinderStatesRequestObject) (gen.ListFinderStatesResponseObject, error) {
	return gen.ListFinderStates200JSONResponse{Rows: []gen.FinderStateRow{}}, nil
}
