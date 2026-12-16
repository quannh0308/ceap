package agent

import (
	"context"
	"errors"
	"testing"
)

type fakeStore struct {
	on      bool
	claimed map[string]bool
	saved   []Proposal
	err     error
}

func (s *fakeStore) ReadEnabled(context.Context) (bool, error) { return s.on, s.err }

func (s *fakeStore) ClaimItem(_ context.Context, id string) (bool, error) {
	if s.claimed[id] {
		return false, nil
	}
	s.claimed[id] = true
	return true, nil
}

func (s *fakeStore) SaveProposal(_ context.Context, p Proposal) error {
	s.saved = append(s.saved, p)
	return nil
}

type fakeAudit struct{ n int }

func (a *fakeAudit) RecordProposal(context.Context, Proposal) error { a.n++; return nil }

func newService(on bool, budget *fakeBudget) (*Service, *fakeStore, *fakeAudit) {
	st, au := &fakeStore{on: on, claimed: map[string]bool{}}, &fakeAudit{}
	m := &fakeModel{turns: []turn{{tool: ProposeTool, args: proposal}, {tool: ProposeTool, args: proposal}}}
	return &Service{Agent: newAgent(m, budget, map[string]int{}), Store: st, Audit: au}, st, au
}

func TestHandleItemFilesOneProposalPerItem(t *testing.T) {
	s, st, au := newService(true, &fakeBudget{cap: 1})
	first, err := s.HandleItem(context.Background(), failedRun)
	second, _ := s.HandleItem(context.Background(), failedRun)
	if err != nil || first != OutcomeFiled || second != OutcomeDuplicate || len(st.saved) != 1 || au.n != 1 {
		t.Fatalf("%s %s %d %d %v", first, second, len(st.saved), au.n, err)
	}
}

func TestHandleItemDoesNothingWhenOff(t *testing.T) {
	s, st, _ := newService(false, &fakeBudget{cap: 1})
	got, _ := s.HandleItem(context.Background(), failedRun)
	if got != OutcomeOff || len(st.claimed) != 0 {
		t.Fatalf("%s %v", got, st.claimed)
	}
	st.err = errors.New("boom")
	if _, err := s.HandleItem(context.Background(), failedRun); err == nil {
		t.Fatal("want error")
	}
}

func TestHandleItemSavesAPausedProposal(t *testing.T) {
	s, st, _ := newService(true, &fakeBudget{deny: true})
	got, err := s.HandleItem(context.Background(), failedRun)
	if err != nil || got != OutcomePaused || st.saved[0].Status != StatusPaused {
		t.Fatalf("%s %+v %v", got, st.saved, err)
	}
}
