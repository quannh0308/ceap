package org

import (
	"context"
	"errors"
	"slices"
)

// UnitView is a unit as one person sees it: in reach with numbers, or above the reach as a name only.
type UnitView struct {
	Unit
	InReach bool
	Members int
	Grip    *Grip
}

// MemberView is a role on a unit, or a role held above it that also holds on it.
type MemberView struct {
	Member
	UnitName  string
	Inherited bool
}

type MemberList struct {
	Unit          UnitView
	Items         []MemberView
	People        []Person
	CanAdminister bool
}

// Units lists the units in reach with their member counts, and the units above them as names only, parents first.
func (m *Manager) Units(ctx context.Context, sub string) (Org, []UnitView, error) {
	o, err := m.Resolver.Org(ctx)
	if err != nil {
		return Org{}, nil, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return Org{}, nil, err
	}
	ms, err := m.Resolver.Memberships(ctx, sub)
	if err != nil {
		return Org{}, nil, err
	}
	reach, above := Reach(t, ms), map[string]bool{}
	for id := range reach {
		for _, a := range t.Ancestors(id) {
			above[a.ID] = !reach[a.ID]
		}
	}
	out := []UnitView{}
	for _, u := range t.Subtree(o.Root) {
		v, err := m.viewOf(ctx, t, ms, u, reach[u.ID], above[u.ID])
		if err != nil {
			return Org{}, nil, err
		}
		if v != nil {
			out = append(out, *v)
		}
	}
	return o, out, nil
}

func (m *Manager) viewOf(ctx context.Context, t Tree, ms []Member, u Unit, inReach, above bool) (*UnitView, error) {
	if above {
		return &UnitView{Unit: u}, nil
	}
	if !inReach {
		return nil, nil
	}
	members, err := m.Store.ListUnitMembers(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	v := UnitView{Unit: u, InReach: true, Members: len(members)}
	if g, ok := HighestRole(t, ms, u); ok {
		v.Grip = &g
	}
	return &v, nil
}

// Unit reads one unit in reach, or a unit above the reach as a name only; any other unit is not found.
func (m *Manager) Unit(ctx context.Context, sub, id string) (UnitView, error) {
	_, views, err := m.Units(ctx, sub)
	if err != nil {
		return UnitView{}, err
	}
	i := slices.IndexFunc(views, func(v UnitView) bool { return v.ID == id })
	if i < 0 {
		return UnitView{}, ErrNotFound
	}
	return views[i], nil
}

// Members lists the roles on a unit and the roles above it; an admin of the unit also gets the people to choose from.
func (m *Manager) Members(ctx context.Context, sub, id string) (MemberList, error) {
	t, u, err := m.unitOf(ctx, id)
	if err != nil {
		return MemberList{}, err
	}
	g, err := m.authorize(ctx, sub, u, Read)
	if err != nil {
		return MemberList{}, err
	}
	out := MemberList{Unit: UnitView{Unit: u, InReach: true, Grip: &g}, CanAdminister: Holds(g.Role, Administer)}
	for _, at := range append(t.Ancestors(id), u) {
		members, err := m.Store.ListUnitMembers(ctx, at.ID)
		if err != nil {
			return MemberList{}, err
		}
		for _, mb := range members {
			out.Items = append(out.Items, MemberView{Member: mb, UnitName: at.Name, Inherited: at.ID != id})
		}
	}
	out.Unit.Members = len(out.Items)
	if out.CanAdminister {
		out.People, err = m.Store.ListPeople(ctx, DefaultOrg)
	}
	return out, err
}

// Me records a signed-in person once, so an admin can give them a role, and lists their roles and reach.
func (m *Manager) Me(ctx context.Context, p Person) ([]MemberView, []UnitView, *Org, error) {
	if p.Sub == "" {
		return nil, nil, nil, ErrNoPerson
	}
	o, views, err := m.Units(ctx, p.Sub)
	if errors.Is(err, ErrNotSetUp) {
		return []MemberView{}, []UnitView{}, nil, nil
	}
	if err != nil {
		return nil, nil, nil, err
	}
	if _, seen := m.seen.LoadOrStore(p.Sub, true); !seen {
		if err := m.Store.PutPerson(ctx, DefaultOrg, p); err != nil {
			return nil, nil, nil, err
		}
	}
	t, _ := m.Resolver.Tree(ctx)
	ms, _ := m.Resolver.Memberships(ctx, p.Sub)
	roles := make([]MemberView, 0, len(ms))
	for _, mb := range ms {
		if u, ok := t.Unit(mb.Unit); ok {
			roles = append(roles, MemberView{Member: mb, UnitName: u.Name})
		}
	}
	return roles, views, &o, nil
}

// Mode reads the stage switch for a person with any role on the organization.
func (m *Manager) Mode(ctx context.Context, sub string) (Mode, error) {
	o, err := m.Resolver.Org(ctx)
	if err != nil {
		return "", err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return "", err
	}
	root, _ := t.Unit(o.Root)
	if _, err := m.authorize(ctx, sub, root, Read); err != nil {
		return "", err
	}
	return m.Resolver.Mode(ctx)
}
