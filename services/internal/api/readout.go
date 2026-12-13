package api

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/readout"
	"github.com/quannh0308/ceap/services/internal/store"
)

const (
	readoutRetrySeconds = 10
	readoutRunLimit     = 100
)

type ExtrasSource interface {
	ReadExtras(ctx context.Context, programID string, version int) (readout.Extras, error)
}

type ReadoutDeps struct {
	Queries readout.QueryRunner
	Extras  ExtrasSource
}

func (s *Server) GetProgramReadout(ctx context.Context, req gen.GetProgramReadoutRequestObject) (gen.GetProgramReadoutResponseObject, error) {
	v, err := s.deps.Programs.GetLatestProgram(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	b, problems := program.ParseBundle([]byte(v.SpecYAML), []byte(v.GapsSQL))
	if len(problems) > 0 {
		return nil, &program.ProblemsError{Problems: problems}
	}
	w, err := resolveReadoutWindow(req.Params, s.deps.Now())
	if err != nil {
		return nil, err
	}
	x, err := s.deps.Readouts.Extras.ReadExtras(ctx, req.Id, v.Version)
	if err != nil {
		return nil, err
	}
	if x.Champion, err = s.readChampion(ctx, b.Spec); err != nil {
		return nil, err
	}
	r, err := readout.BuildReadout(ctx, s.deps.Readouts.Queries, b.Spec, w, x)
	if errors.Is(err, readout.ErrPending) {
		body := gen.Error{Code: "readout_pending", Message: "the readout query is still running", Details: []any{}}
		return gen.GetProgramReadout503JSONResponse{Body: body, Headers: gen.GetProgramReadout503ResponseHeaders{RetryAfter: readoutRetrySeconds}}, nil
	}
	if err != nil {
		return nil, err
	}
	out := convertReadout(r)
	n, err := s.countOverRateLimit(ctx, req.Id, w)
	if err != nil {
		return nil, err
	}
	if n > 0 {
		out.OverRateLimit = &n
	}
	return gen.GetProgramReadout200JSONResponse(out), nil
}

func (s *Server) countOverRateLimit(ctx context.Context, programID string, w readout.Window) (int, error) {
	if s.deps.Catalog == nil || s.deps.Counts == nil {
		return 0, nil
	}
	runs, err := s.deps.Catalog.ListProgramRuns(ctx, programID, readoutRunLimit)
	if err != nil {
		return 0, err
	}
	total := 0
	for i := range runs {
		r := &runs[i]
		if r.Mode != store.ModeLive || r.RunDay < w.From || r.RunDay > w.To {
			continue
		}
		c, err := s.deps.Counts.CountRunActions(ctx, r.RunID)
		if err != nil {
			return 0, err
		}
		total += c.RateLimited
	}
	return total, nil
}

func (s *Server) readChampion(ctx context.Context, spec program.Spec) (*readout.Champion, error) {
	if spec.Rank == nil || s.deps.Models.Registry == nil {
		return nil, nil
	}
	v, found, err := s.deps.Models.Registry.GetChampion(ctx, spec.Rank.Model)
	if err != nil || !found {
		return nil, err
	}
	return &readout.Champion{Version: v.Version, OfflineLift: v.Metrics.Lift}, nil
}
