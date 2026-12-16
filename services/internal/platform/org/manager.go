package org

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

// Store is the state table as the tree, members and the stage switch need it.
type Store interface {
	Reader
	PutUnit(ctx context.Context, u Unit) error
	SaveUnits(ctx context.Context, units []Unit) error
	DeleteUnit(ctx context.Context, u Unit) error
	CountUnitObjects(ctx context.Context, unit string) (int, error)
	ListUnitMembers(ctx context.Context, unit string) ([]Member, error)
	PutMember(ctx context.Context, m Member) error
	DeleteMember(ctx context.Context, sub, unit string) error
	ListPeople(ctx context.Context, org string) ([]Person, error)
	PutPerson(ctx context.Context, org string, p Person) error
	PutMode(ctx context.Context, m Mode) error
}

// Manager changes the tree and the roles; every change checks the caller's role and writes one audit entry.
type Manager struct {
	Store    Store
	Records  Records
	Resolver *Resolver
	Trail    audit.Trail
	Now      func() time.Time

	seen sync.Map
}

const settingsPage = "/settings/organization"

func (m *Manager) authorize(ctx context.Context, sub string, target Unit, right Right) (Grip, error) {
	if sub == "" {
		return Grip{}, ErrNoPerson
	}
	g, found, err := m.Resolver.RoleOn(ctx, sub, target)
	if err != nil {
		return Grip{}, err
	}
	if !found {
		return Grip{}, m.refuseOutside(ctx, sub, target, right)
	}
	if !Holds(g.Role, right) {
		return g, &ForbiddenError{Need: right, Unit: target.ID, UnitName: target.Name}
	}
	return g, nil
}

func (m *Manager) refuseOutside(ctx context.Context, sub string, target Unit, right Right) error {
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return err
	}
	ms, err := m.Resolver.Memberships(ctx, sub)
	if err != nil {
		return err
	}
	for _, mb := range ms {
		if u, ok := t.Unit(mb.Unit); ok && target.Covers(u) {
			return &ForbiddenError{Need: right, Unit: target.ID, UnitName: target.Name}
		}
	}
	return fmt.Errorf("unit %s: %w", target.ID, ErrNotFound)
}

func (m *Manager) unitOf(ctx context.Context, id string) (Tree, Unit, error) {
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return Tree{}, Unit{}, err
	}
	u, ok := t.Unit(id)
	if !ok {
		return t, Unit{}, fmt.Errorf("unit %s: %w", id, ErrNotFound)
	}
	return t, u, nil
}

func (m *Manager) parentOf(t Tree, u Unit) Unit {
	if p, ok := t.Unit(u.Parent); ok {
		return p
	}
	return u
}

func (m *Manager) record(ctx context.Context, sub, unit, verb, text string, obj Unit) error {
	if m.Trail.Store == nil {
		return nil
	}
	_, err := m.Trail.Record(ctx, audit.Entry{Unit: unit, Actor: sub, ActorKind: audit.ActorPerson, Verb: verb, Text: text,
		Object: audit.Object{Kind: "unit", ID: obj.ID, Label: obj.Name, To: settingsPage}})
	return err
}

func (m *Manager) AddUnit(ctx context.Context, sub, parent, name, kind string) (Unit, error) {
	t, p, err := m.unitOf(ctx, parent)
	if err != nil {
		return Unit{}, err
	}
	if _, err := m.authorize(ctx, sub, p, Administer); err != nil {
		return Unit{}, err
	}
	u, err := t.PlanAdd(parent, name, kind)
	if err != nil {
		return Unit{}, err
	}
	if err := m.Store.PutUnit(ctx, u); err != nil {
		return Unit{}, err
	}
	m.Resolver.Forget()
	return u, m.record(ctx, sub, u.ID, "unit.add", fmt.Sprintf("Added the unit %s (%s) below %s", u.Name, u.Kind, p.Name), u)
}

func (m *Manager) RenameUnit(ctx context.Context, sub, id, name, kind string) (Unit, error) {
	t, u, err := m.unitOf(ctx, id)
	if err != nil {
		return Unit{}, err
	}
	if _, err := m.authorize(ctx, sub, m.parentOf(t, u), Administer); err != nil {
		return Unit{}, err
	}
	next, err := t.PlanRename(id, name, kind)
	if err != nil {
		return Unit{}, err
	}
	if err := m.Store.SaveUnits(ctx, []Unit{next}); err != nil {
		return Unit{}, err
	}
	m.Resolver.Forget()
	text := fmt.Sprintf("Renamed the unit %s (%s) to %s (%s)", u.Name, u.Kind, next.Name, next.Kind)
	return next, m.record(ctx, sub, u.ID, "unit.rename", text, next)
}

func (m *Manager) RemoveUnit(ctx context.Context, sub, id string) error {
	t, u, err := m.unitOf(ctx, id)
	if err != nil {
		return err
	}
	if _, err := m.authorize(ctx, sub, m.parentOf(t, u), Administer); err != nil {
		return err
	}
	members, err := m.Store.ListUnitMembers(ctx, id)
	if err != nil {
		return err
	}
	objects, err := m.Store.CountUnitObjects(ctx, id)
	if err != nil {
		return err
	}
	if err := t.CheckRemove(id, len(members), objects); err != nil {
		return err
	}
	if err := m.Store.DeleteUnit(ctx, u); err != nil {
		return err
	}
	m.Resolver.Forget()
	return m.record(ctx, sub, u.Parent, "unit.remove", fmt.Sprintf("Removed the unit %s from %s", u.Name, t.Names(u.Parent)), u)
}

func (m *Manager) MoveUnit(ctx context.Context, sub, id, parent string) (Unit, error) {
	t, u, err := m.unitOf(ctx, id)
	if err != nil {
		return Unit{}, err
	}
	_, p, err := m.unitOf(ctx, parent)
	if err != nil {
		return Unit{}, err
	}
	for _, at := range []Unit{m.parentOf(t, u), p} {
		if _, err := m.authorize(ctx, sub, at, Administer); err != nil {
			return Unit{}, err
		}
	}
	moved, err := t.PlanMove(id, parent)
	if err != nil {
		return Unit{}, err
	}
	if err := m.Store.SaveUnits(ctx, moved); err != nil {
		return Unit{}, err
	}
	m.Resolver.Forget()
	text := fmt.Sprintf("Moved the unit %s and %d units below it from %s to %s", u.Name, len(moved)-1, t.Names(u.Parent), t.Names(parent))
	return moved[0], m.record(ctx, sub, u.ID, "unit.move", text, u)
}

func (m *Manager) SetMember(ctx context.Context, sub, unitID, person string, role Role) (MemberView, error) {
	_, u, err := m.unitOf(ctx, unitID)
	if err != nil {
		return MemberView{}, err
	}
	if _, err := m.authorize(ctx, sub, u, Administer); err != nil {
		return MemberView{}, err
	}
	who, err := m.findPerson(ctx, person)
	if err != nil {
		return MemberView{}, err
	}
	if role != Admin {
		if err := m.keepAnAdmin(ctx, u, person); err != nil {
			return MemberView{}, err
		}
	}
	mb := Member{Sub: person, Unit: u.ID, Role: role, Email: who.Email, By: sub, At: m.Now().UTC()}
	if err := m.Store.PutMember(ctx, mb); err != nil {
		return MemberView{}, err
	}
	m.Resolver.Forget(person)
	return MemberView{Member: mb, UnitName: u.Name}, m.record(ctx, sub, u.ID, "member.set", fmt.Sprintf("Gave %s the role %s on %s", cmpOr(who.Email, person), role, u.Name), u)
}

func (m *Manager) RemoveMember(ctx context.Context, sub, unitID, person string) error {
	_, u, err := m.unitOf(ctx, unitID)
	if err != nil {
		return err
	}
	if _, err := m.authorize(ctx, sub, u, Administer); err != nil {
		return err
	}
	if err := m.keepAnAdmin(ctx, u, person); err != nil {
		return err
	}
	if err := m.Store.DeleteMember(ctx, person, u.ID); err != nil {
		return err
	}
	m.Resolver.Forget(person)
	return m.record(ctx, sub, u.ID, "member.remove", fmt.Sprintf("Removed the role of %s on %s", person, u.Name), u)
}

func (m *Manager) findPerson(ctx context.Context, sub string) (Person, error) {
	people, err := m.Store.ListPeople(ctx, DefaultOrg)
	if err != nil {
		return Person{}, err
	}
	i := slices.IndexFunc(people, func(p Person) bool { return p.Sub == sub })
	if i < 0 {
		return Person{}, fmt.Errorf("person %s: %w", sub, ErrNotFound)
	}
	return people[i], nil
}

func (m *Manager) keepAnAdmin(ctx context.Context, u Unit, person string) error {
	if u.Parent != "" {
		return nil
	}
	members, err := m.Store.ListUnitMembers(ctx, u.ID)
	if err != nil {
		return err
	}
	for _, mb := range members {
		if mb.Role == Admin && mb.Sub != person {
			return nil
		}
	}
	return ErrLastAdmin
}

func (m *Manager) SetMode(ctx context.Context, sub string, mode Mode) error {
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return err
	}
	o, err := m.Resolver.Org(ctx)
	if err != nil {
		return err
	}
	root, _ := t.Unit(o.Root)
	if _, err := m.authorize(ctx, sub, root, Administer); err != nil {
		return err
	}
	if err := m.Store.PutMode(ctx, mode); err != nil {
		return err
	}
	m.Resolver.Forget()
	return m.record(ctx, sub, root.ID, "org.mode", "Set the access checks to "+string(mode), root)
}
