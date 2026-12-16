package api

import (
	"context"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/agent"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var agentNow = time.Date(2026, 12, 13, 12, 0, 0, 0, time.UTC)

type fakeAgentStore struct {
	items []agent.Proposal
	on    bool
	err   error
}

func (f *fakeAgentStore) ListProposals(context.Context) ([]agent.Proposal, error) {
	return f.items, f.err
}
func (f *fakeAgentStore) ReadEnabled(context.Context) (bool, error) { return f.on, f.err }
func (f *fakeAgentStore) CapUSD() float64                           { return 0.25 }

func (f *fakeAgentStore) ReadDay(context.Context, string) (store.AgentDay, error) {
	return store.AgentDay{SpentUSD: 0.01}, f.err
}

func (f *fakeAgentStore) WriteEnabled(_ context.Context, on bool, _ string, _ time.Time) error {
	f.on = on
	return f.err
}

func (f *fakeAgentStore) DecideProposal(_ context.Context, id, status, actor string, at time.Time) (agent.Proposal, error) {
	for i := range f.items {
		if f.items[i].ItemID == id && f.items[i].Status == agent.StatusOpen {
			f.items[i].Status, f.items[i].DecidedBy, f.items[i].DecidedAt = status, actor, at
			return f.items[i], nil
		}
	}
	return agent.Proposal{}, store.ErrProposalNotOpen
}

func newAgentServer(st *fakeAgentStore, audit *fakeAudit, approver bool) *Server {
	return NewServer(config.Config{Stage: "dev"}, Deps{
		Agent: st, Audit: audit, Now: func() time.Time { return agentNow }, NewID: func() string { return "a1" },
		Person: func(context.Context) string { return "p1" }, IsAppApprover: func(context.Context) bool { return approver },
	})
}

func seedProposals() *fakeAgentStore {
	return &fakeAgentStore{items: []agent.Proposal{
		{ItemID: "run-r1", Kind: "RunFailed", Status: agent.StatusOpen, CreatedAt: agentNow.Add(-time.Hour)},
		{ItemID: "run-r0", Kind: "RunFailed", Status: agent.StatusPaused, CreatedAt: agentNow.Add(-2 * time.Hour)},
		{ItemID: "conn-p", Kind: "ConnectionDisabled", Status: agent.StatusAccepted, DecidedBy: "p2", DecidedAt: agentNow.Add(-48 * time.Hour), CreatedAt: agentNow.Add(-50 * time.Hour)},
		{ItemID: "run-old", Kind: "RunFailed", Status: agent.StatusDismissed, DecidedBy: "p2", DecidedAt: agentNow.Add(-40 * 24 * time.Hour), CreatedAt: agentNow.Add(-41 * 24 * time.Hour)},
	}}
}

func TestListProposalsNewestFirstAndPausedToday(t *testing.T) {
	got, err := newAgentServer(seedProposals(), &fakeAudit{}, false).ListProposals(context.Background(), gen.ListProposalsRequestObject{})
	list := got.(gen.ListProposals200JSONResponse)
	if err != nil || len(list.Items) != 4 || list.Items[0].ItemId != "run-r1" || !list.Paused || list.Items[2].DecidedBy == nil {
		t.Fatalf("%+v %v", list, err)
	}
	empty, _ := NewServer(config.Config{}, Deps{}).ListProposals(context.Background(), gen.ListProposalsRequestObject{})
	if len(empty.(gen.ListProposals200JSONResponse).Items) != 0 {
		t.Fatal("want empty")
	}
}

func TestDecideProposalRecordsTheDecisionOnce(t *testing.T) {
	audit := &fakeAudit{}
	s := newAgentServer(seedProposals(), audit, false)
	body := &gen.DecideProposalJSONRequestBody{Decision: gen.ProposalDecisionDecisionAccept}
	got, err := s.DecideProposal(context.Background(), gen.DecideProposalRequestObject{ItemId: "run-r1", Body: body})
	p := got.(gen.DecideProposal200JSONResponse)
	if err != nil || p.Status != gen.ProposalStatusAccepted || *p.DecidedBy != "p1" || len(audit.entries) != 1 || audit.entries[0].Action != "accepted" {
		t.Fatalf("%+v %v %+v", p, err, audit.entries)
	}
	_, err = s.DecideProposal(context.Background(), gen.DecideProposalRequestObject{ItemId: "run-r1", Body: body})
	if status, _ := MapError(err); status != http.StatusConflict {
		t.Fatalf("second decision: %d", status)
	}
}

func TestDecideProposalRejectsBadInput(t *testing.T) {
	s := newAgentServer(seedProposals(), &fakeAudit{}, false)
	_, err := s.DecideProposal(context.Background(), gen.DecideProposalRequestObject{ItemId: "run-r1", Body: &gen.DecideProposalJSONRequestBody{Decision: "maybe"}})
	if status, _ := MapError(err); status != http.StatusBadRequest {
		t.Fatalf("got %d", status)
	}
	none := NewServer(config.Config{}, Deps{Person: func(context.Context) string { return "p1" }})
	_, err = none.DecideProposal(context.Background(), gen.DecideProposalRequestObject{ItemId: "x"})
	if status, _ := MapError(err); status != http.StatusNotFound {
		t.Fatalf("got %d", status)
	}
	anon := NewServer(config.Config{}, Deps{Person: func(context.Context) string { return "" }})
	if _, err := anon.DecideProposal(context.Background(), gen.DecideProposalRequestObject{ItemId: "x"}); err == nil {
		t.Fatal("want error")
	}
}

func TestAgentSettingsShowTheAcceptRate(t *testing.T) {
	got, err := newAgentServer(seedProposals(), &fakeAudit{}, false).GetAgentSettings(context.Background(), gen.GetAgentSettingsRequestObject{})
	out := got.(gen.GetAgentSettings200JSONResponse)
	if err != nil || out.Enabled || out.Decided30d != 1 || out.Accepted30d != 1 || *out.AcceptRate30d != 1 || out.BudgetUsd != 0.25 {
		t.Fatalf("%+v %v", out, err)
	}
	failing := &fakeAgentStore{err: errors.New("boom")}
	if _, err := newAgentServer(failing, &fakeAudit{}, false).GetAgentSettings(context.Background(), gen.GetAgentSettingsRequestObject{}); err == nil {
		t.Fatal("want error")
	}
}

func TestPutAgentSettingsNeedsAnApprover(t *testing.T) {
	st, audit := seedProposals(), &fakeAudit{}
	req := gen.PutAgentSettingsRequestObject{Body: &gen.PutAgentSettingsJSONRequestBody{Enabled: true}}
	if _, err := newAgentServer(st, audit, false).PutAgentSettings(context.Background(), req); !errors.Is(err, ErrNotAppApprover) {
		t.Fatalf("got %v", err)
	}
	got, err := newAgentServer(st, audit, true).PutAgentSettings(context.Background(), req)
	if err != nil || !got.(gen.PutAgentSettings200JSONResponse).Enabled || audit.entries[0].Action != "agent_on" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := newAgentServer(st, audit, true).PutAgentSettings(context.Background(), gen.PutAgentSettingsRequestObject{}); err == nil {
		t.Fatal("want error")
	}
}
