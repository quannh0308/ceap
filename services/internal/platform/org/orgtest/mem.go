// Package orgtest holds an in-memory org store for tests of the packages that use units and roles.
package orgtest

import (
	"context"
	"slices"
	"sync"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// Mem is an in-memory store with the same conditions as the state table: new records only once, unit saves only at the next rev.
type Mem struct {
	mu      sync.Mutex
	Orgs    map[string]org.Org
	Units   map[string]org.Unit
	Members map[string]org.Member
	People  map[string]org.Person
	Owners  map[string]org.Owner
	Grants  []org.Grant
	Enforce org.Mode
	Reads   int
	Fail    error
}

func NewMem() *Mem {
	return &Mem{Orgs: map[string]org.Org{}, Units: map[string]org.Unit{}, Members: map[string]org.Member{}, People: map[string]org.Person{}, Owners: map[string]org.Owner{}}
}

func memberKey(sub, unit string) string { return sub + "|" + unit }

func ownerKey(kind, id string) string { return kind + "|" + id }

func (m *Mem) read() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.Reads++
	return m.Fail
}

func (m *Mem) GetOrg(_ context.Context, id string) (org.Org, bool, error) {
	if err := m.read(); err != nil {
		return org.Org{}, false, err
	}
	o, ok := m.Orgs[id]
	return o, ok, nil
}

func (m *Mem) PutOrg(_ context.Context, o org.Org) error {
	if _, ok := m.Orgs[o.ID]; ok {
		return org.ErrExists
	}
	m.Orgs[o.ID] = o
	return nil
}

func (m *Mem) ListUnits(_ context.Context, orgID string) ([]org.Unit, error) {
	if err := m.read(); err != nil {
		return nil, err
	}
	out := []org.Unit{}
	for _, u := range m.Units {
		if u.Org == orgID {
			out = append(out, u)
		}
	}
	return out, nil
}

// ListUnitsNow is every unit, for tests that build a tree directly.
func (m *Mem) ListUnitsNow() []org.Unit {
	out, _ := m.ListUnits(context.Background(), org.DefaultOrg)
	return out
}

func (m *Mem) PutUnit(_ context.Context, u org.Unit) error {
	if _, ok := m.Units[u.ID]; ok {
		return org.ErrExists
	}
	m.Units[u.ID] = u
	return nil
}

func (m *Mem) SaveUnits(_ context.Context, units []org.Unit) error {
	for _, u := range units {
		if m.Units[u.ID].Rev != u.Rev-1 {
			return org.ErrConflict
		}
	}
	for _, u := range units {
		m.Units[u.ID] = u
	}
	return nil
}

func (m *Mem) DeleteUnit(_ context.Context, u org.Unit) error {
	if m.Units[u.ID].Rev != u.Rev {
		return org.ErrConflict
	}
	delete(m.Units, u.ID)
	return nil
}

func (m *Mem) CountUnitObjects(_ context.Context, unit string) (int, error) {
	n := 0
	for _, o := range m.Owners {
		if o.Unit == unit {
			n++
		}
	}
	return n, nil
}

func (m *Mem) ListMemberships(_ context.Context, sub string) ([]org.Member, error) {
	if err := m.read(); err != nil {
		return nil, err
	}
	out := []org.Member{}
	for _, mb := range m.Members {
		if mb.Sub == sub {
			out = append(out, mb)
		}
	}
	return out, nil
}

func (m *Mem) ListUnitMembers(_ context.Context, unit string) ([]org.Member, error) {
	out := []org.Member{}
	for _, mb := range m.Members {
		if mb.Unit == unit {
			out = append(out, mb)
		}
	}
	slices.SortFunc(out, func(a, b org.Member) int { return compare(a.Sub, b.Sub) })
	return out, nil
}

func compare(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

func (m *Mem) PutMember(_ context.Context, mb org.Member) error {
	m.Members[memberKey(mb.Sub, mb.Unit)] = mb
	return nil
}

func (m *Mem) PutNewMember(_ context.Context, mb org.Member) error {
	if _, ok := m.Members[memberKey(mb.Sub, mb.Unit)]; ok {
		return org.ErrExists
	}
	m.Members[memberKey(mb.Sub, mb.Unit)] = mb
	return nil
}

func (m *Mem) DeleteMember(_ context.Context, sub, unit string) error {
	if _, ok := m.Members[memberKey(sub, unit)]; !ok {
		return org.ErrNotFound
	}
	delete(m.Members, memberKey(sub, unit))
	return nil
}

func (m *Mem) ListPeople(_ context.Context, _ string) ([]org.Person, error) {
	out := []org.Person{}
	for _, p := range m.People {
		out = append(out, p)
	}
	slices.SortFunc(out, func(a, b org.Person) int { return compare(a.Sub, b.Sub) })
	return out, nil
}

func (m *Mem) PutPerson(_ context.Context, _ string, p org.Person) error {
	if _, ok := m.People[p.Sub]; !ok {
		m.People[p.Sub] = p
	}
	return nil
}

func (m *Mem) PutNewPerson(_ context.Context, _ string, p org.Person) error {
	if _, ok := m.People[p.Sub]; ok {
		return org.ErrExists
	}
	m.People[p.Sub] = p
	return nil
}

func (m *Mem) GetOwner(_ context.Context, kind, id string) (org.Owner, bool, error) {
	if err := m.read(); err != nil {
		return org.Owner{}, false, err
	}
	o, ok := m.Owners[ownerKey(kind, id)]
	return o, ok, nil
}

func (m *Mem) PutOwner(_ context.Context, o org.Owner) error {
	if _, ok := m.Owners[ownerKey(o.Kind, o.ID)]; ok {
		return org.ErrExists
	}
	m.Owners[ownerKey(o.Kind, o.ID)] = o
	return nil
}

func (m *Mem) ListGrants(_ context.Context, kind, id string) ([]org.Grant, error) {
	out := []org.Grant{}
	for _, g := range m.Grants {
		if g.Kind == kind && g.ID == id {
			out = append(out, g)
		}
	}
	return out, nil
}

func (m *Mem) GetMode(_ context.Context) (org.Mode, bool, error) {
	if err := m.read(); err != nil {
		return "", false, err
	}
	return m.Enforce, m.Enforce != "", nil
}

func (m *Mem) PutMode(_ context.Context, mode org.Mode) error {
	m.Enforce = mode
	return nil
}

func (m *Mem) PutNewMode(_ context.Context, mode org.Mode) error {
	if m.Enforce != "" {
		return org.ErrExists
	}
	m.Enforce = mode
	return nil
}

// Example builds the mockup's organization: Example Group, Retail with Orders and delivery and Customer care, Payments with Fraud.
func Example() *Mem {
	m := NewMem()
	m.Orgs[org.DefaultOrg] = org.Org{ID: org.DefaultOrg, Name: "Example Group", Root: org.RootUnit}
	add := func(id, parent, name, kind string, path ...string) {
		m.Units[id] = org.Unit{ID: id, Org: org.DefaultOrg, Parent: parent, Path: path, Name: name, Kind: kind, Rev: 1}
	}
	add(org.RootUnit, "", "Example Group", "organization", org.RootUnit)
	add("u_retail", org.RootUnit, "Retail", "business unit", org.RootUnit, "u_retail")
	add("u_orders", "u_retail", "Orders and delivery", "team", org.RootUnit, "u_retail", "u_orders")
	add("u_care", "u_retail", "Customer care", "team", org.RootUnit, "u_retail", "u_care")
	add("u_payments", org.RootUnit, "Payments", "business unit", org.RootUnit, "u_payments")
	add("u_fraud", "u_payments", "Fraud", "team", org.RootUnit, "u_payments", "u_fraud")
	return m
}

// Give records a person and one role on a unit.
func (m *Mem) Give(sub, unit string, role org.Role) {
	m.People[sub] = org.Person{Sub: sub, Email: sub + "@example.com"}
	m.Members[memberKey(sub, unit)] = org.Member{Sub: sub, Unit: unit, Role: role, Email: sub + "@example.com"}
}
