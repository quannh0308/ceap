package org

import (
	"context"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

// SweepResult counts what the daily sweep did.
type SweepResult struct {
	Warned   int
	Expired  int
	Released int
}

// SweepGrants warns both units' admins 7 days before a grant expires, and deletes expired grants with an audit entry.
func (m *Manager) SweepGrants(ctx context.Context) (SweepResult, error) {
	var res SweepResult
	r, err := m.records()
	if err != nil {
		return res, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return res, err
	}
	now := m.Now().UTC()
	for _, u := range t.Subtree(RootUnit) {
		gs, err := r.ListUnitGrants(ctx, u.ID)
		if err != nil {
			return res, err
		}
		for _, g := range gs {
			if err := m.sweepOne(ctx, r, t, g, now, &res); err != nil {
				return res, err
			}
		}
	}
	return res, nil
}

func (m *Manager) sweepOne(ctx context.Context, r Records, t Tree, g Grant, now time.Time, res *SweepResult) error {
	to, _ := t.Unit(g.Unit)
	if o, found, err := r.GetOwner(ctx, g.Kind, g.ID); err != nil {
		return err
	} else if found {
		g.Owner = o.Unit
	}
	switch {
	case !now.Before(g.Expires):
		if err := r.DeleteGrant(ctx, g.Kind, g.ID, g.Unit); err != nil {
			return err
		}
		res.Expired++
		return m.recordSystem(ctx, g.Owner, "grant.expire", fmt.Sprintf("The %s grant of %s on the %s %s ended on %s", g.Level, to.Name, g.Kind, g.ID, g.Expires.Format(time.DateOnly)), g)
	case g.Warned || g.Expires.After(now.AddDate(0, 0, WarnDays)):
		return nil
	}
	text := fmt.Sprintf("The %s grant of %s on the %s %s expires on %s; renew it in Settings > Organization > Sharing", g.Level, to.Name, g.Kind, g.ID, g.Expires.Format(time.DateOnly))
	for _, unit := range []string{g.Owner, g.Unit} {
		n := Notice{Unit: unit, Key: fmt.Sprintf("T#%s#%s#%s#%s", now.Format(time.RFC3339Nano), g.Kind, g.ID, g.Unit), Kind: NoticeGrant, Text: text, At: now}
		if err := r.PutNotice(ctx, n); err != nil {
			return err
		}
	}
	g.Warned = true
	res.Warned++
	return r.PutGrant(ctx, g)
}

func (m *Manager) recordSystem(ctx context.Context, unit, verb, text string, g Grant) error {
	if m.Trail.Store == nil {
		return nil
	}
	_, err := m.Trail.Record(ctx, audit.Entry{Unit: unit, Actor: "ceap", ActorKind: audit.ActorCEAP, Verb: verb, Text: text,
		Object: audit.Object{Kind: g.Kind, ID: g.ID, Label: g.ID, To: sharingTo}})
	return err
}
