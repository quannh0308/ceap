package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/business"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/program"
)

func (s *Server) ListDatasetQuestions(ctx context.Context, req gen.ListDatasetQuestionsRequestObject) (gen.ListDatasetQuestionsResponseObject, error) {
	if err := dataset.ValidateDatasetID(req.Id); err != nil {
		return nil, err
	}
	programs, all, err := s.readCatalog(ctx)
	if err != nil {
		return nil, err
	}
	src := business.Sources{Versions: s.deps.DatasetVersions, Profiles: s.deps.Profiles, Programs: programs}
	g, err := business.LoadGroup(ctx, src, req.Id)
	if err != nil {
		return nil, err
	}
	q := s.deps.Readouts.Queries
	if g, err = business.Discover(ctx, q, src, g, all); err != nil {
		return nil, err
	}
	r, err := business.Mine(ctx, q, g)
	if err != nil {
		return nil, err
	}
	return gen.ListDatasetQuestions200JSONResponse(convertQuestions(req.Id, r)), nil
}

func (s *Server) readCatalog(ctx context.Context) ([]program.Version, []dataset.Dataset, error) {
	if s.deps.Catalog == nil {
		return nil, nil, nil
	}
	programs, err := s.deps.Catalog.ListPrograms(ctx)
	if err != nil {
		return nil, nil, err
	}
	all, err := s.deps.Catalog.ListDatasets(ctx)
	return programs, all, err
}

func convertQuestions(id string, r business.Result) gen.DatasetQuestions {
	out := gen.DatasetQuestions{Id: id, Probes: r.Probes, Questions: []gen.DataQuestion{}}
	for _, read := range r.Reads {
		out.Reads = append(out.Reads, struct {
			Dataset string `json:"dataset"`
			Version int    `json:"version"`
		}{read.Dataset, read.Version})
	}
	for i := range r.Questions {
		f := &r.Questions[i]
		q := gen.DataQuestion{Kind: f.Kind, Dataset: f.Dataset, Columns: f.Columns, Question: f.Question, Finding: f.Finding,
			Score: f.Score, Support: f.Support, Sql: f.SQL, Action: f.Action}
		for _, b := range f.Chart {
			q.Chart = append(q.Chart, struct {
				Label string  `json:"label"`
				Value float64 `json:"value"`
			}{b.Label, b.Value})
		}
		if q.Chart == nil {
			q.Chart = []struct {
				Label string  `json:"label"`
				Value float64 `json:"value"`
			}{}
		}
		out.Questions = append(out.Questions, q)
	}
	return out
}
