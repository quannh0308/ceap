package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func (s *Server) AcceptQuestionDrill(ctx context.Context, req gen.AcceptQuestionDrillRequestObject) (gen.AcceptQuestionDrillResponseObject, error) {
	if err := dataset.ValidateDatasetID(req.Id); err != nil {
		return nil, err
	}
	if s.deps.Questions == nil {
		return nil, dataset.ErrNotFound
	}
	st, ok, err := s.deps.Questions.ReadQuestions(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	if !ok || req.N < 0 || req.N >= len(st.Result.Questions) || st.Result.Questions[req.N].Drill == nil {
		return nil, fmt.Errorf("drill %d of %s: %w", req.N, req.Id, dataset.ErrNotFound)
	}
	if err := s.runDrill(ctx, st.Result.Questions[req.N].Drill); err != nil {
		return nil, err
	}
	if err := s.deps.Questions.WriteQuestions(ctx, st); err != nil {
		return nil, fmt.Errorf("store drill of %s: %w", req.Id, err)
	}
	return gen.AcceptQuestionDrill200JSONResponse(convertStored(req.Id, st, business.StatusReady)), nil
}

func (s *Server) runDrill(ctx context.Context, d *business.Drill) error {
	src := business.Sources{Versions: s.deps.DatasetVersions, Profiles: s.deps.Profiles}
	t, err := business.LoadTable(ctx, src, d.Dataset)
	if err != nil {
		return err
	}
	sql, err := business.BuildDrillSQL(t, d.Filter, d.GroupBy)
	if err != nil {
		return fmt.Errorf("drill of %s: %w", d.Dataset, dataset.ErrInvalid)
	}
	rows, err := s.deps.Readouts.Queries.RunQuery(ctx, sql, nil)
	if err != nil {
		return fmt.Errorf("run drill of %s: %w", d.Dataset, err)
	}
	now := s.deps.Now().UTC()
	d.SQL, d.AcceptedAt, d.Rows = sql, &now, make([][]string, len(rows))
	for i, r := range rows {
		d.Rows[i] = r
	}
	return nil
}
