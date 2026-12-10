package api

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/readout"
)

const readoutRetrySeconds = 10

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
	r, err := readout.BuildReadout(ctx, s.deps.Readouts.Queries, b.Spec, w, x)
	if errors.Is(err, readout.ErrPending) {
		body := gen.Error{Code: "readout_pending", Message: "the readout query is still running", Details: []any{}}
		return gen.GetProgramReadout503JSONResponse{Body: body, Headers: gen.GetProgramReadout503ResponseHeaders{RetryAfter: readoutRetrySeconds}}, nil
	}
	if err != nil {
		return nil, err
	}
	return gen.GetProgramReadout200JSONResponse(convertReadout(r)), nil
}
