package api

import (
	"context"
	"slices"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	budgetAllowed  = "allowed"
	budgetDeferred = "deferred"
)

func (s *Server) GetRunAction(ctx context.Context, req gen.GetRunActionRequestObject) (gen.GetRunActionResponseObject, error) {
	a, err := s.deps.ActionDetails.GetAction(ctx, req.RunId, req.ActionId)
	if err != nil {
		return nil, err
	}
	out := gen.ActionDetail{
		ActionId: a.ActionID, RunId: req.RunId, ProgramId: a.ProgramID, Kind: a.Kind, Arm: string(chooser.ArmTreated), Status: a.Status,
		Ev: gen.ActionEv{PSuccess: a.PSuccess, Cost: a.Cost, Value: a.EV}, Considered: convertConsidered(a.Considered),
		Budget: gen.BudgetDecision{Decision: budgetAllowed, Keys: []string{}},
	}
	if a.Status == store.StatusDeferred {
		out.Budget.Decision = budgetDeferred
		out.Budget.Keys = append(out.Budget.Keys, a.Reason)
	}
	r, found, err := s.deps.ActionDetails.GetResult(ctx, req.RunId, req.ActionId)
	if err != nil || !found {
		return gen.GetRunAction200JSONResponse(out), err
	}
	out.Result = &gen.ActionResult{Kind: r.Kind, Source: r.Source, CapturedAt: r.CapturedAt.UTC()}
	schema, ok, err := s.readProgramSchema(ctx, a.ProgramID)
	if err != nil {
		return nil, err
	}
	if ok && !slices.Contains(schema.PIIColumns, a.Field) {
		out.Result.Answer = optionalString(r.Answer)
	}
	return gen.GetRunAction200JSONResponse(out), nil
}

func convertConsidered(options []chooser.Option) []gen.ConsideredOption {
	out := make([]gen.ConsideredOption, len(options))
	for i, o := range options {
		out[i] = gen.ConsideredOption{Kind: o.Kind, Available: o.Available, Reason: optionalString(o.Reason)}
		if o.Available {
			out[i].Ev = &gen.ActionEv{PSuccess: o.PSuccess, Cost: o.Cost, Value: o.EV}
		}
	}
	return out
}
