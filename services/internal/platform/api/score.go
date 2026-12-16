package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type RecordScorer interface {
	ScoreRecord(ctx context.Context, programID string, r gen.ScoreRequest) (gen.OnlineScore, error)
}

func (s *Server) PostProgramScore(ctx context.Context, req gen.PostProgramScoreRequestObject) (gen.PostProgramScoreResponseObject, error) {
	if s.deps.Scorer == nil {
		return nil, dataset.ErrNotFound
	}
	if req.Body == nil || req.Body.Subject == "" || len(req.Body.Subject) > 128 {
		return nil, &dataset.FieldError{Field: "subject", Reason: "must be 1 to 128 characters"}
	}
	out, err := s.deps.Scorer.ScoreRecord(ctx, req.Id, *req.Body)
	if err != nil {
		return nil, err
	}
	return gen.PostProgramScore200JSONResponse(out), nil
}
