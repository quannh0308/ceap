package main

import (
	"context"
	"errors"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/executor/enrich"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// unitRules reads the unit of a program and the limits on its path.
type unitRules struct {
	owners  org.OwnerReader
	limiter *org.Limiter
}

func (u unitRules) contact(ctx context.Context, programID string) (org.Contact, error) {
	if u.limiter == nil {
		return org.Contact{}, nil
	}
	t, err := u.limiter.Resolver.Tree(ctx)
	if errors.Is(err, org.ErrNotSetUp) {
		return org.Contact{}, nil
	}
	if err != nil {
		return org.Contact{}, err
	}
	unit, err := org.UnitOf(ctx, u.owners, "program", programID)
	if err != nil {
		return org.Contact{}, err
	}
	return org.EffectiveContact(t, unit), nil
}

// contactShares adds the 30-day count of asks to one person by every unit, under the strictest rule on the path.
func contactShares(c org.Contact, a arbiter.Pending, now time.Time) arbiter.Pending {
	if !arbiter.IsPersonChannel(a.Action.Channel) {
		return a
	}
	if c.AsksFrom != "" {
		a.Shares = append(a.Shares, arbiter.Person30Key(a.Action.PersonKey, c.AsksPerPerson30d, now))
	}
	a.Quiet = c.QuietAt(now)
	return a
}

func (u unitRules) checkAI(ctx context.Context, programID string, cost float64) error {
	unit, err := org.UnitOf(ctx, u.owners, "program", programID)
	if err != nil {
		return err
	}
	_, err = u.limiter.CheckStart(ctx, unit, org.KindAI, cost, time.Time{})
	return err
}

// unitSpend adds each model call's cost to the program and to every unit on its path.
type unitSpend struct {
	enrich.SpendStore
	rules unitRules
}

func (s unitSpend) AddSpend(ctx context.Context, programID string, day time.Time, usd float64) error {
	if err := s.SpendStore.AddSpend(ctx, programID, day, usd); err != nil {
		return err
	}
	unit, err := org.UnitOf(ctx, s.rules.owners, "program", programID)
	if err != nil {
		return err
	}
	return s.rules.limiter.AddSpend(ctx, unit, org.KindAI, usd)
}
