package api

import (
	"context"
	"maps"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func (s *Server) buildGapDeps() gap.Deps {
	return gap.Deps{
		Programs: s.deps.Programs, Datasets: s.deps.DatasetVersions, Runs: s.deps.Runs, Starter: s.deps.Starter,
		Events: s.deps.Events, Executors: s.deps.Ask.Configs, NewID: s.deps.NewID, Now: s.deps.Now,
	}
}

func buildRunRequest(id string, body *gen.PreviewRequest) gap.PreviewRequest {
	in := gap.PreviewRequest{ProgramID: id}
	if body != nil && body.Version != nil {
		in.Version = *body.Version
	}
	if body != nil && body.RunDay != nil {
		in.RunDay = *body.RunDay
	}
	return in
}

func (s *Server) PostProgramRun(ctx context.Context, req gen.PostProgramRunRequestObject) (gen.PostProgramRunResponseObject, error) {
	in := buildRunRequest(req.Id, req.Body)
	if err := s.checkRunReads(ctx, in.ProgramID, in.Version); err != nil {
		return nil, err
	}
	r, err := gap.StartLiveRun(ctx, s.buildGapDeps(), in)
	if err != nil {
		return nil, err
	}
	return gen.PostProgramRun201JSONResponse{RunId: r.RunID, Status: r.Status}, nil
}

func (s *Server) PostRunApproval(ctx context.Context, req gen.PostRunApprovalRequestObject) (gen.PostRunApprovalResponseObject, error) {
	decision := gap.DecisionApprove
	if req.Body != nil && req.Body.Decision != nil {
		decision = string(*req.Body.Decision)
	}
	r, err := gap.ApproveRun(ctx, s.buildGapDeps(), req.Id, s.deps.Person(ctx), readApprovalVia(ctx), decision)
	if err != nil {
		return nil, err
	}
	by, at := r.ApprovedBy, r.ApprovedAt
	if decision == gap.DecisionReject {
		by, at = s.deps.Person(ctx), r.FinishedAt
	}
	if err := s.recordRunDecision(ctx, r.RunID, r.ProgramID, decision); err != nil {
		return nil, err
	}
	return gen.PostRunApproval200JSONResponse{RunId: r.RunID, Status: r.Status, ApprovedBy: by, ApprovedAt: at.UTC()}, nil
}

func (s *Server) PostProgramPreview(ctx context.Context, req gen.PostProgramPreviewRequestObject) (gen.PostProgramPreviewResponseObject, error) {
	in := buildRunRequest(req.Id, req.Body)
	if err := s.checkRunReads(ctx, in.ProgramID, in.Version); err != nil {
		return nil, err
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
		Preview: convertPreview(r.Preview), DatasetsRead: convertReads(r.Reads),
	}
	if !r.FinishedAt.IsZero() {
		out.FinishedAt = new(r.FinishedAt.UTC())
	}
	if r.ErrorCode != "" {
		out.Error = &gen.RunError{Code: r.ErrorCode, Message: r.ErrorMessage}
	}
	if r.Preview != nil {
		out.Autofill, out.Enrich = convertAutofill(r.Preview.Autofill), convertEnrich(r.Preview.Enrich)
	}
	if r.ApprovedBy != "" {
		out.ApprovedBy, out.ApprovedAt = &r.ApprovedBy, new(r.ApprovedAt.UTC())
	}
	if r.Mode == store.ModeLive {
		counts, err := s.deps.Counts.CountRunActions(ctx, r.RunID)
		if err != nil {
			return nil, err
		}
		out.Counts = convertCounts(r.Preview, counts)
	}
	if req.Params.Include != nil && *req.Params.Include == gen.Gaps {
		if err := s.attachGaps(ctx, &out, req.Params); err != nil {
			return nil, err
		}
	}
	return gen.GetRun200JSONResponse(out), nil
}

func convertCounts(p *chooser.Preview, c store.ActionCounts) *gen.RunCounts {
	out := &gen.RunCounts{Allowed: c.Allowed, Deferred: c.Deferred, Executed: c.Executed, Failed: c.Failed, Answered: c.Answered}
	if c.RateLimited > 0 {
		out.OverRateLimit = &c.RateLimited
	}
	if r := c.Receipts; r != (store.ReceiptCounts{}) {
		out.Receipts = &gen.RunReceipts{Sent: r.Sent, Skipped: r.Skipped, Failed: r.Failed}
	}
	if p != nil {
		out.Gaps, out.None = p.GapsFound, p.Proposed[chooser.KindNone]
	}
	return out
}

func convertAutofill(a *chooser.AutofillSummary) *gen.AutofillSummary {
	if a == nil {
		return nil
	}
	out := &gen.AutofillSummary{
		MinConfidence: a.MinConfidence, MeanConfidence: a.MeanConfidence, FellThrough: a.FellThrough,
		Fills: maps.Clone(a.Fills), Masked: make([]gen.MaskedCheck, len(a.Masked)),
	}
	if out.Fills == nil {
		out.Fills = map[string]int{}
	}
	out.Masked = convertMasked(a.Masked)
	return out
}

func convertMasked(checks []chooser.MaskedCheck) []gen.MaskedCheck {
	out := make([]gen.MaskedCheck, len(checks))
	for i, m := range checks {
		out[i] = gen.MaskedCheck{
			Field: m.Field, Masked: m.Masked, Filled: m.Filled, Correct: m.Correct, Accuracy: m.Accuracy,
			Coverage: m.Coverage, SmallSample: m.SmallSample, BlockedLowAccuracy: m.BlockedLowAccuracy,
		}
	}
	return out
}

func convertEnrich(e *chooser.EnrichSummary) *gen.EnrichSummary {
	if e == nil {
		return nil
	}
	out := &gen.EnrichSummary{
		MinConfidence: e.MinConfidence, CostPerCallUsd: e.CostPerCallUSD, CapUsd: e.CapUSD, Calls: e.Calls, Fills: e.Fills,
		OverBudget: e.OverBudget, NoFill: maps.Clone(e.NoFill), TokensIn: e.TokensIn, TokensOut: e.TokensOut,
		SpentUsd: e.SpentUSD, EstimatedUsd: e.EstimatedUSD, Masked: convertMasked(e.Masked),
	}
	if out.NoFill == nil {
		out.NoFill = map[string]int{}
	}
	return out
}

func countHeldOut(p *chooser.Preview) int {
	acted := 0
	for _, n := range p.Proposed {
		acted += n
	}
	return max(p.EligibleGaps-acted, 0)
}

func convertPreview(p *chooser.Preview) *gen.Preview {
	if p == nil {
		return nil
	}
	out := &gen.Preview{
		DatasetRows: p.DatasetRows, GapsFound: p.GapsFound, Subjects: p.Subjects, EligibleGaps: p.EligibleGaps,
		EligibleSubjects: p.EligibleSubjects, HoldoutEstimate: p.HoldoutEstimate, Holdout: countHeldOut(p),
		NotEligible: maps.Clone(p.NotEligible), Proposed: maps.Clone(p.Proposed), Notes: maps.Clone(p.Notes),
		Budget: []gen.BudgetUse{}, Sample: []gen.SampleGap{},
		Cost: gen.PreviewCost{Usd: p.Cost.USD, GlueDpuSeconds: p.Cost.GlueDPUSeconds, AthenaBytes: p.Cost.AthenaBytes, PaidApiCalls: p.Cost.PaidAPICalls},
	}
	if p.Cost.ModelUSD > 0 {
		out.Cost.ModelUsd = &p.Cost.ModelUSD
	}
	if o := p.Cost.Online; o != nil {
		out.Cost.Online = &gen.OnlineCost{ScoresPerMonth: o.ScoresPerMonth, UsdPerMonth: o.USDPerMonth}
	}
	for _, b := range p.Budget {
		out.Budget = append(out.Budget, gen.BudgetUse{Key: b.Key, Proposed: b.Proposed, Cap: b.Cap, DaysNeeded: b.DaysNeeded})
	}
	for i := range p.Sample {
		g := &p.Sample[i]
		sample := gen.SampleGap{GapId: g.GapID, Subject: g.Subject, Field: g.Field, Eligible: g.Eligible}
		sample.Proposed, sample.Value, sample.Question = optionalString(g.Proposed), optionalString(g.Value), optionalString(g.Question)
		if len(g.Citations) > 0 {
			sample.Citations = &g.Citations
		}
		out.Sample = append(out.Sample, sample)
	}
	return out
}

func readApprovalVia(ctx context.Context) string {
	if via := ReadActingVia(ctx); via != "" {
		return via
	}
	return ViaPerson
}

func convertReads(reads []store.DatasetRead) *[]gen.DatasetRead {
	if len(reads) == 0 {
		return nil
	}
	out := make([]gen.DatasetRead, 0, len(reads))
	for _, r := range reads {
		out = append(out, gen.DatasetRead{Name: r.Name, Dataset: r.DatasetID, Version: r.Version})
	}
	return &out
}
