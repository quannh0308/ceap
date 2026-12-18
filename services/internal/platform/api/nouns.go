package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// SetRowNoun keeps what a person calls one row of a family table; every count of that table then uses it.
func (s *Server) SetRowNoun(ctx context.Context, req gen.SetRowNounRequestObject) (gen.SetRowNounResponseObject, error) {
	if req.Body == nil || s.deps.Home.Blobs == nil {
		return nil, fmt.Errorf("nouns of %s: %w", req.Id, dataset.ErrInvalid)
	}
	f, _, err := s.loadFamily(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if _, ok := f.Nouns[req.Body.Dataset]; !ok {
		return nil, &dataset.FieldError{Field: "dataset", Reason: req.Body.Dataset + " is not a table of this family"}
	}
	if _, err := home.WriteNoun(ctx, s.deps.Home.Blobs, f.ID, req.Body.Dataset, req.Body.Noun, s.deps.Now().UTC()); err != nil {
		return nil, &dataset.FieldError{Field: "noun", Reason: err.Error()}
	}
	set, err := home.ReadNouns(ctx, s.deps.Home.Blobs, f.ID)
	if err != nil {
		return nil, err
	}
	f.SetNouns(set)
	return gen.SetRowNoun200JSONResponse{Nouns: f.Nouns}, nil
}
