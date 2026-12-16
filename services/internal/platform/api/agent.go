package api

import (
	"context"
	"errors"
	"net/http"
	"sort"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/agent"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const acceptWindow = 30 * 24 * time.Hour

var ErrAgentNotConfigured = errors.New("the operations agent is not set up in this stage")

type AgentStore interface {
	ListProposals(ctx context.Context) ([]agent.Proposal, error)
	DecideProposal(ctx context.Context, itemID, status, actor string, at time.Time) (agent.Proposal, error)
	ReadEnabled(ctx context.Context) (bool, error)
	WriteEnabled(ctx context.Context, on bool, actor string, at time.Time) error
	ReadDay(ctx context.Context, day string) (store.AgentDay, error)
	CapUSD() float64
}

func (s *Server) ListProposals(ctx context.Context, req gen.ListProposalsRequestObject) (gen.ListProposalsResponseObject, error) {
	out := gen.ListProposals200JSONResponse{Items: []gen.Proposal{}}
	reach, err := readReach(ctx, req.Params.Unit)
	if err != nil {
		return nil, err
	}
	if s.deps.Agent == nil {
		return out, nil
	}
	items, err := s.deps.Agent.ListProposals(ctx)
	if err != nil {
		return nil, err
	}
	if items, err = access.Keep(ctx, reach, "list_proposals", "read", items, proposalObject); err != nil {
		return nil, err
	}
	sort.Slice(items, func(i, j int) bool { return items[i].CreatedAt.After(items[j].CreatedAt) })
	for i := range items {
		out.Paused = out.Paused || (items[i].Status == agent.StatusPaused && sameDay(items[i].CreatedAt, s.deps.Now()))
		out.Items = append(out.Items, convertProposal(&items[i]))
	}
	return out, nil
}

func (s *Server) DecideProposal(ctx context.Context, req gen.DecideProposalRequestObject) (gen.DecideProposalResponseObject, error) {
	person := s.deps.Person(ctx)
	if person == "" {
		return nil, dataset.ErrNoActor
	}
	if s.deps.Agent == nil {
		return nil, ErrAgentNotConfigured
	}
	if req.Body == nil || !req.Body.Decision.Valid() {
		return nil, &dataset.FieldError{Field: "decision", Reason: "must be accept or dismiss"}
	}
	status := agent.StatusDismissed
	if req.Body.Decision == gen.ProposalDecisionDecisionAccept {
		status = agent.StatusAccepted
	}
	p, err := s.deps.Agent.DecideProposal(ctx, req.ItemId, status, person, s.deps.Now())
	if err != nil {
		return nil, err
	}
	if err := s.writeAudit(ctx, person, status, "proposal "+req.ItemId); err != nil {
		return nil, err
	}
	return gen.DecideProposal200JSONResponse(convertProposal(&p)), nil
}

func (s *Server) GetAgentSettings(ctx context.Context, _ gen.GetAgentSettingsRequestObject) (gen.GetAgentSettingsResponseObject, error) {
	out, err := s.readAgentSettings(ctx)
	if err != nil {
		return nil, err
	}
	return gen.GetAgentSettings200JSONResponse(out), nil
}

func (s *Server) PutAgentSettings(ctx context.Context, req gen.PutAgentSettingsRequestObject) (gen.PutAgentSettingsResponseObject, error) {
	person, err := s.checkAppApprover(ctx)
	if err != nil {
		return nil, err
	}
	if s.deps.Agent == nil {
		return nil, ErrAgentNotConfigured
	}
	if req.Body == nil {
		return nil, &dataset.FieldError{Field: "enabled", Reason: "is required"}
	}
	if err := s.deps.Agent.WriteEnabled(ctx, req.Body.Enabled, person, s.deps.Now()); err != nil {
		return nil, err
	}
	action := map[bool]string{true: "agent_on", false: "agent_off"}[req.Body.Enabled]
	if err := s.writeAudit(ctx, person, action, "operations agent"); err != nil {
		return nil, err
	}
	out, err := s.readAgentSettings(ctx)
	if err != nil {
		return nil, err
	}
	return gen.PutAgentSettings200JSONResponse(out), nil
}

func (s *Server) readAgentSettings(ctx context.Context) (gen.AgentSettings, error) {
	if s.deps.Agent == nil {
		return gen.AgentSettings{}, nil
	}
	on, err := s.deps.Agent.ReadEnabled(ctx)
	if err != nil {
		return gen.AgentSettings{}, err
	}
	day, err := s.deps.Agent.ReadDay(ctx, s.deps.Now().UTC().Format(time.DateOnly))
	if err != nil {
		return gen.AgentSettings{}, err
	}
	items, err := s.deps.Agent.ListProposals(ctx)
	if err != nil {
		return gen.AgentSettings{}, err
	}
	out := gen.AgentSettings{Enabled: on, BudgetUsd: float32(s.deps.Agent.CapUSD()), SpentTodayUsd: float32(day.SpentUSD)}
	out.Decided30d, out.Accepted30d = countDecisions(items, s.deps.Now().Add(-acceptWindow))
	if out.Decided30d > 0 {
		rate := float32(out.Accepted30d) / float32(out.Decided30d)
		out.AcceptRate30d = &rate
	}
	return out, nil
}

func countDecisions(items []agent.Proposal, since time.Time) (decided, accepted int) {
	for i := range items {
		if items[i].DecidedAt.Before(since) || items[i].DecidedBy == "" {
			continue
		}
		decided++
		if items[i].Status == agent.StatusAccepted {
			accepted++
		}
	}
	return decided, accepted
}

func sameDay(a, b time.Time) bool {
	return a.UTC().Format(time.DateOnly) == b.UTC().Format(time.DateOnly)
}

func convertProposal(p *agent.Proposal) gen.Proposal {
	out := gen.Proposal{
		ItemId: p.ItemID, Kind: gen.ProposalKind(p.Kind), Subject: p.Subject, Cause: p.Cause, What: p.What, Why: p.Why,
		Evidence: append([]string{}, p.Evidence...), Change: p.Change, Effect: p.Effect, Confidence: gen.ProposalConfidence(p.Confidence),
		Status: gen.ProposalStatus(p.Status), ToolCalls: p.ToolCalls, CostUsd: float32(p.CostUSD), CreatedAt: p.CreatedAt,
	}
	if p.DecidedBy != "" {
		out.DecidedBy, out.DecidedAt = &p.DecidedBy, &p.DecidedAt
	}
	return out
}

func mapAgentError(err error, body gen.Error) (int, gen.Error, bool) {
	switch {
	case errors.Is(err, store.ErrProposalNotOpen):
		body.Code, body.Message = "conflict", "the proposal is not open: it is still being analysed or was already decided"
		return http.StatusConflict, body, true
	case errors.Is(err, ErrAgentNotConfigured):
		body.Code, body.Message = "not_found", err.Error()
		return http.StatusNotFound, body, true
	}
	return 0, body, false
}
