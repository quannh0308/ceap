package agent

import (
	"context"
	"errors"
	"fmt"
)

type Store interface {
	ReadEnabled(ctx context.Context) (bool, error)
	ClaimItem(ctx context.Context, itemID string) (bool, error)
	SaveProposal(ctx context.Context, p Proposal) error
}

type Auditor interface {
	RecordProposal(ctx context.Context, p Proposal) error
}

type Service struct {
	Agent *Agent
	Store Store
	Audit Auditor
}

type Outcome string

const (
	OutcomeOff       Outcome = "off"
	OutcomeDuplicate Outcome = "duplicate"
	OutcomeFiled     Outcome = "filed"
	OutcomePaused    Outcome = "paused"
)

func (s *Service) HandleItem(ctx context.Context, item Item) (Outcome, error) {
	on, err := s.Store.ReadEnabled(ctx)
	if err != nil || !on {
		return OutcomeOff, err
	}
	claimed, err := s.Store.ClaimItem(ctx, item.ID)
	if err != nil || !claimed {
		return OutcomeDuplicate, err
	}
	p, err := s.Agent.Analyse(ctx, item)
	outcome := OutcomeFiled
	if errors.Is(err, ErrPaused) {
		outcome = OutcomePaused
	}
	if err := s.Store.SaveProposal(ctx, p); err != nil {
		return outcome, fmt.Errorf("save proposal %s: %w", item.ID, err)
	}
	if err := s.Audit.RecordProposal(ctx, p); err != nil {
		return outcome, fmt.Errorf("audit proposal %s: %w", item.ID, err)
	}
	return outcome, nil
}
