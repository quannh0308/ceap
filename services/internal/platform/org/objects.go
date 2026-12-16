package org

import (
	"context"
	"fmt"
	"slices"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

const (
	GrantRead   = "read"
	GrantUse    = "use"
	GrantDays   = 90
	WarnDays    = 7
	ownershipTo = "/settings/organization?tab=ownership"
	sharingTo   = "/settings/organization?tab=sharing"
)

// OwnedKinds are the kinds of object that have an owner item.
var OwnedKinds = []string{"dataset", "program", "model", "memo", "report"}

// Records is the state table as ownership, grants, data requests and limits need it.
type Records interface {
	GetOwner(ctx context.Context, kind, id string) (Owner, bool, error)
	PutOwner(ctx context.Context, o Owner) error
	MoveOwner(ctx context.Context, o Owner, from string) error
	SetSteward(ctx context.Context, o Owner) error
	ListUnitObjects(ctx context.Context, unit string) ([]Owner, error)
	ListStewarded(ctx context.Context, sub string) ([]Owner, error)
	ListGrants(ctx context.Context, kind, id string) ([]Grant, error)
	ListUnitGrants(ctx context.Context, unit string) ([]Grant, error)
	PutGrant(ctx context.Context, g Grant) error
	DeleteGrant(ctx context.Context, kind, id, unit string) error
	InboxStore
	BudgetStore
}

// ObjectView is one owned object with its unit's name and its grants.
type ObjectView struct {
	Owner
	UnitName string
	Grants   []GrantView
	Override *Channel
}

// GrantView is a grant with the names of both units and whether it expires within 7 days.
type GrantView struct {
	Grant
	Owner    string
	OwnerOf  string
	UnitName string
	Soon     bool
}

func checkKind(kind string) error {
	if !slices.Contains(OwnedKinds, kind) {
		return &FieldError{Field: "kind", Reason: "must be one of dataset, program, model, memo or report"}
	}
	return nil
}

func (m *Manager) records() (Records, error) {
	if m.Records == nil {
		return nil, ErrNotSetUp
	}
	return m.Records, nil
}

func (m *Manager) readOwner(ctx context.Context, kind, id string) (Owner, Unit, error) {
	if err := checkKind(kind); err != nil {
		return Owner{}, Unit{}, err
	}
	r, err := m.records()
	if err != nil {
		return Owner{}, Unit{}, err
	}
	o, found, err := r.GetOwner(ctx, kind, id)
	if err != nil {
		return Owner{}, Unit{}, err
	}
	if !found {
		return Owner{}, Unit{}, fmt.Errorf("%s %s: %w", kind, id, ErrNotFound)
	}
	_, u, err := m.unitOf(ctx, o.Unit)
	return o, u, err
}

func (m *Manager) recordObject(ctx context.Context, sub, unit, verb, text string, o Owner, to string) error {
	if m.Trail.Store == nil {
		return nil
	}
	_, err := m.Trail.Record(ctx, audit.Entry{Unit: unit, Actor: sub, ActorKind: audit.ActorPerson, Verb: verb, Text: text,
		Object: audit.Object{Kind: o.Kind, ID: o.ID, Label: o.ID, To: to}})
	return err
}

// MoveObject moves one object to another unit: an admin of both units may; child records follow the owner item.
func (m *Manager) MoveObject(ctx context.Context, sub, kind, id, to string) (Owner, error) {
	o, from, err := m.readOwner(ctx, kind, id)
	if err != nil {
		return Owner{}, err
	}
	_, dest, err := m.unitOf(ctx, to)
	if err != nil {
		return Owner{}, err
	}
	for _, at := range []Unit{from, dest} {
		if _, err := m.authorize(ctx, sub, at, Administer); err != nil {
			return Owner{}, err
		}
	}
	if from.ID == dest.ID {
		return o, nil
	}
	next := o
	next.Unit, next.At = dest.ID, m.Now().UTC()
	if o.Steward != "" {
		if ok, err := m.holdsRole(ctx, o.Steward, dest); err != nil || !ok {
			next.Steward = ""
		}
	}
	if err := m.Records.MoveOwner(ctx, next, from.ID); err != nil {
		return Owner{}, err
	}
	text := fmt.Sprintf("Moved the %s %s from %s to %s", kind, id, from.Name, dest.Name)
	return next, m.recordObject(ctx, sub, dest.ID, kind+".move", text, next, ownershipTo)
}

func (m *Manager) holdsRole(ctx context.Context, sub string, u Unit) (bool, error) {
	_, found, err := m.Resolver.RoleOn(ctx, sub, u)
	return found, err
}

// SetSteward names the one person who answers for a dataset; the steward must hold a role on the owning unit.
func (m *Manager) SetSteward(ctx context.Context, sub, datasetID, steward string) (Owner, error) {
	o, u, err := m.readOwner(ctx, "dataset", datasetID)
	if err != nil {
		return Owner{}, err
	}
	if _, err := m.authorize(ctx, sub, u, Administer); err != nil {
		return Owner{}, err
	}
	if steward != "" {
		ok, err := m.holdsRole(ctx, steward, u)
		if err != nil {
			return Owner{}, err
		}
		if !ok {
			return Owner{}, &FieldError{Field: "steward", Reason: "must hold a role on " + u.Name}
		}
	}
	o.Steward = steward
	if err := m.Records.SetSteward(ctx, o); err != nil {
		return Owner{}, err
	}
	return o, m.recordObject(ctx, sub, u.ID, "dataset.steward", fmt.Sprintf("Set the steward of %s to %s", datasetID, cmpOr(steward, "nobody")), o, ownershipTo)
}

// GrantInput is what an admin of the owning unit sets on a grant.
type GrantInput struct {
	Kind, ID, Unit string
	Level          string
	JoinHashed     bool
	Expires        time.Time
}

func (m *Manager) checkGrant(t Tree, owner Unit, in *GrantInput) (Unit, error) {
	if in.Level == "" {
		in.Level = GrantRead
	}
	if in.Level != GrantRead && in.Level != GrantUse {
		return Unit{}, &FieldError{Field: "level", Reason: "must be read or use; a grant never gives build, approve or administer"}
	}
	to, ok := t.Unit(in.Unit)
	if !ok {
		return Unit{}, fmt.Errorf("unit %s: %w", in.Unit, ErrNotFound)
	}
	if owner.Covers(to) {
		return Unit{}, &FieldError{Field: "unit", Reason: to.Name + " is already inside " + owner.Name}
	}
	now, limit := m.Now().UTC(), m.Now().UTC().AddDate(0, 0, GrantDays)
	switch {
	case in.Expires.IsZero():
		in.Expires = limit
	case !in.Expires.After(now):
		return Unit{}, &FieldError{Field: "expires", Reason: "must be in the future"}
	case in.Expires.After(limit):
		return Unit{}, &FieldError{Field: "expires", Reason: fmt.Sprintf("must be within %d days; renew the grant to keep it", GrantDays)}
	}
	return to, nil
}

// Grant lets another unit and its subtree read or use one object until it expires.
func (m *Manager) Grant(ctx context.Context, sub string, in GrantInput) (GrantView, error) {
	o, owner, err := m.readOwner(ctx, in.Kind, in.ID)
	if err != nil {
		return GrantView{}, err
	}
	if _, err := m.authorize(ctx, sub, owner, Administer); err != nil {
		return GrantView{}, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return GrantView{}, err
	}
	to, err := m.checkGrant(t, owner, &in)
	if err != nil {
		return GrantView{}, err
	}
	g := Grant{Kind: in.Kind, ID: in.ID, Unit: to.ID, Level: in.Level, JoinHashed: in.JoinHashed, Expires: in.Expires, Owner: owner.ID}
	if err := m.Records.PutGrant(ctx, g); err != nil {
		return GrantView{}, err
	}
	text := fmt.Sprintf("Gave %s a %s grant on the %s %s until %s", to.Name, g.Level, in.Kind, in.ID, g.Expires.Format(time.DateOnly))
	return m.viewGrant(t, g), m.recordObject(ctx, sub, owner.ID, "grant.set", text, o, sharingTo)
}

// Revoke deletes a grant; an admin of the owning unit may.
func (m *Manager) Revoke(ctx context.Context, sub, kind, id, unit string) error {
	o, owner, err := m.readOwner(ctx, kind, id)
	if err != nil {
		return err
	}
	if _, err := m.authorize(ctx, sub, owner, Administer); err != nil {
		return err
	}
	if err := m.Records.DeleteGrant(ctx, kind, id, unit); err != nil {
		return err
	}
	return m.recordObject(ctx, sub, owner.ID, "grant.remove", fmt.Sprintf("Removed the grant of %s on the %s %s", unit, kind, id), o, sharingTo)
}

func (m *Manager) viewGrant(t Tree, g Grant) GrantView {
	v := GrantView{Grant: g, Soon: !g.Expires.After(m.Now().UTC().AddDate(0, 0, WarnDays))}
	if u, ok := t.Unit(g.Unit); ok {
		v.UnitName = u.Name
	}
	if u, ok := t.Unit(g.Owner); ok {
		v.Owner, v.OwnerOf = u.ID, u.Name
	}
	return v
}

// ObjectGrants lists the grants of one object.
func (m *Manager) ObjectGrants(ctx context.Context, kind, id string) ([]GrantView, error) {
	o, _, err := m.readOwner(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return nil, err
	}
	gs, err := m.Records.ListGrants(ctx, kind, id)
	if err != nil {
		return nil, err
	}
	out := make([]GrantView, 0, len(gs))
	for _, g := range gs {
		g.Owner = o.Unit
		out = append(out, m.viewGrant(t, g))
	}
	return out, nil
}

// Owned lists the objects owned by a unit and its subtree, each with its grants, for the Ownership and Sharing tabs.
func (m *Manager) Owned(ctx context.Context, sub, unitID string) ([]ObjectView, error) {
	t, u, err := m.unitOf(ctx, unitID)
	if err != nil {
		return nil, err
	}
	if _, err := m.authorize(ctx, sub, u, Read); err != nil {
		return nil, err
	}
	if _, err := m.records(); err != nil {
		return nil, err
	}
	out := []ObjectView{}
	for _, su := range t.Subtree(u.ID) {
		objs, err := m.Records.ListUnitObjects(ctx, su.ID)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			v, err := m.viewObject(ctx, t, su, o)
			if err != nil {
				return nil, err
			}
			out = append(out, v)
		}
	}
	return out, nil
}

func (m *Manager) viewObject(ctx context.Context, t Tree, u Unit, o Owner) (ObjectView, error) {
	v := ObjectView{Owner: o, UnitName: u.Name}
	gs, err := m.Records.ListGrants(ctx, o.Kind, o.ID)
	if err != nil {
		return ObjectView{}, err
	}
	for _, g := range gs {
		g.Owner = o.Unit
		v.Grants = append(v.Grants, m.viewGrant(t, g))
	}
	return v, nil
}

// Received lists the grants a unit and the units above it received; each holds on the unit's subtree.
func (m *Manager) Received(ctx context.Context, sub, unitID string) ([]GrantView, error) {
	t, u, err := m.unitOf(ctx, unitID)
	if err != nil {
		return nil, err
	}
	if _, err := m.authorize(ctx, sub, u, Read); err != nil {
		return nil, err
	}
	if _, err := m.records(); err != nil {
		return nil, err
	}
	out := []GrantView{}
	for _, a := range append(t.Ancestors(u.ID), u) {
		gs, err := m.Records.ListUnitGrants(ctx, a.ID)
		if err != nil {
			return nil, err
		}
		for _, g := range gs {
			out = append(out, m.viewGrant(t, g))
		}
	}
	return out, nil
}
