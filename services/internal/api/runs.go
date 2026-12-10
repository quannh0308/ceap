package api

import (
	"context"
	"maps"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/chooser"
	"github.com/quannh0308/ceap/services/internal/gap"
)

func (s *Server) buildGapDeps() gap.Deps {
	return gap.Deps{
		Programs: s.deps.Programs, Datasets: s.deps.DatasetVersions, Runs: s.deps.Runs, Starter: s.deps.Starter,
		Events: s.deps.Events, NewID: s.deps.NewID, Now: s.deps.Now,
	}
}

func (s *Server) PostProgramPreview(ctx context.Context, req gen.PostProgramPreviewRequestObject) (gen.PostProgramPreviewResponseObject, error) {
	in := gap.PreviewRequest{ProgramID: req.Id}
	if req.Body != nil && req.Body.Version != nil {
		in.Version = *req.Body.Version
	}
	if req.Body != nil && req.Body.RunDay != nil {
		in.RunDay = *req.Body.RunDay
	}
	r, err := gap.StartPreview(ctx, s.buildGapDeps(), in)
	if err != nil {
		return nil, err
	}
	return gen.PostProgramPreview202JSONResponse{RunId: r.RunID, Status: r.Status}, nil
}

func (s *Server) GetRun(ctx context.Context, req gen.GetRunRequestObject) (gen.GetRunResponseObject, error) {
	r, err := s.deps.Runs.GetRun(ctx, req.Id)
	if err != nil {
		return nil, err
	}
	out := gen.Run{
		RunId: r.RunID, ProgramId: r.ProgramID, ProgramVersion: r.ProgramVersion, DatasetVersion: r.DatasetVersion,
		Mode: gen.RunMode(r.Mode), Status: gen.RunStatus(r.Status), RunDay: r.RunDay, StartedAt: r.StartedAt.UTC(),
		Preview: convertPreview(r.Preview),
	}
	if !r.FinishedAt.IsZero() {
		at := r.FinishedAt.UTC()
		out.FinishedAt = &at
	}
	if r.ErrorCode != "" {
		out.Error = &gen.RunError{Code: r.ErrorCode, Message: r.ErrorMessage}
	}
	return gen.GetRun200JSONResponse(out), nil
}

func convertPreview(p *chooser.Preview) *gen.Preview {
	if p == nil {
		return nil
	}
	out := &gen.Preview{
		DatasetRows: p.DatasetRows, GapsFound: p.GapsFound, Subjects: p.Subjects, EligibleGaps: p.EligibleGaps,
		EligibleSubjects: p.EligibleSubjects, HoldoutEstimate: p.HoldoutEstimate,
		NotEligible: maps.Clone(p.NotEligible), Proposed: maps.Clone(p.Proposed), Notes: maps.Clone(p.Notes),
		Budget: []gen.BudgetUse{}, Sample: []gen.SampleGap{},
		Cost: gen.PreviewCost{Usd: p.Cost.USD, GlueDpuSeconds: p.Cost.GlueDPUSeconds, AthenaBytes: p.Cost.AthenaBytes, PaidApiCalls: p.Cost.PaidAPICalls},
	}
	for _, b := range p.Budget {
		out.Budget = append(out.Budget, gen.BudgetUse{Key: b.Key, Proposed: b.Proposed, Cap: b.Cap, DaysNeeded: b.DaysNeeded})
	}
	for _, g := range p.Sample {
		sample := gen.SampleGap{GapId: g.GapID, Subject: g.Subject, Field: g.Field, Eligible: g.Eligible}
		if g.Proposed != "" {
			sample.Proposed = &g.Proposed
		}
		out.Sample = append(out.Sample, sample)
	}
	return out
}
