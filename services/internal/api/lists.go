package api

import (
	"context"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/store"
)

type Catalog interface {
	ListDatasets(ctx context.Context) ([]dataset.Dataset, error)
	ListPrograms(ctx context.Context) ([]program.Version, error)
	ListProgramRuns(ctx context.Context, programID string, limit int) ([]store.Run, error)
}

func (s *Server) ListDatasets(ctx context.Context, _ gen.ListDatasetsRequestObject) (gen.ListDatasetsResponseObject, error) {
	datasets, err := s.deps.Catalog.ListDatasets(ctx)
	if err != nil {
		return nil, fmt.Errorf("list datasets: %w", err)
	}
	items := make([]gen.DatasetSummary, 0, len(datasets))
	for i := range datasets {
		d := &datasets[i]
		items = append(items, gen.DatasetSummary{Id: d.ID, Version: d.Version, Status: gen.DatasetStatus(d.Status), RowCount: d.RowCount, UpdatedAt: d.UpdatedAt.UTC()})
	}
	return gen.ListDatasets200JSONResponse{Items: items}, nil
}

func (s *Server) ListPrograms(ctx context.Context, _ gen.ListProgramsRequestObject) (gen.ListProgramsResponseObject, error) {
	programs, err := s.deps.Catalog.ListPrograms(ctx)
	if err != nil {
		return nil, fmt.Errorf("list programs: %w", err)
	}
	items := make([]gen.ProgramSummary, 0, len(programs))
	for i := range programs {
		p := &programs[i]
		runs, err := s.deps.Catalog.ListProgramRuns(ctx, p.ID, 1)
		if err != nil {
			return nil, fmt.Errorf("list programs: %w", err)
		}
		item := gen.ProgramSummary{Id: p.ID, Version: p.Version, Dataset: p.DatasetID, Joins: program.ReadJoins(p.SpecYAML)}
		if len(runs) > 0 {
			item.LastRunStatus = &runs[0].Status
		}
		items = append(items, item)
	}
	return gen.ListPrograms200JSONResponse{Items: items}, nil
}

func (s *Server) ListProgramRuns(ctx context.Context, req gen.ListProgramRunsRequestObject) (gen.ListProgramRunsResponseObject, error) {
	limit := store.ListPageSize
	if req.Params.Limit != nil {
		limit = *req.Params.Limit
	}
	if limit < 1 || limit > store.ListPageSize {
		return nil, &dataset.FieldError{Field: "limit", Reason: fmt.Sprintf("must be from 1 to %d", store.ListPageSize)}
	}
	runs, err := s.deps.Catalog.ListProgramRuns(ctx, req.Id, limit)
	if err != nil {
		return nil, fmt.Errorf("list runs of %s: %w", req.Id, err)
	}
	items := make([]gen.RunSummary, 0, len(runs))
	for i := range runs {
		r := &runs[i]
		items = append(items, gen.RunSummary{RunId: r.RunID, Mode: r.Mode, Status: r.Status, StartedAt: r.StartedAt})
	}
	return gen.ListProgramRuns200JSONResponse{Items: items}, nil
}
