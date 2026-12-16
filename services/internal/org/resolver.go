package org

import (
	"context"
	"sync"
	"time"
)

// Reader is what the resolver reads; every read is one GetItem or one Query.
type Reader interface {
	GetOrg(ctx context.Context, org string) (Org, bool, error)
	ListUnits(ctx context.Context, org string) ([]Unit, error)
	ListMemberships(ctx context.Context, sub string) ([]Member, error)
	GetMode(ctx context.Context) (Mode, bool, error)
}

type cached[V any] struct {
	value V
	until time.Time
}

// Resolver reads the organization, its tree, people's roles and the stage mode, and keeps each for 60 seconds.
type Resolver struct {
	Store Reader
	Now   func() time.Time

	mu      sync.Mutex
	org     *cached[Org]
	tree    *cached[Tree]
	mode    *cached[Mode]
	members map[string]cached[[]Member]
}

func NewResolver(st Reader, now func() time.Time) *Resolver {
	if now == nil {
		now = time.Now
	}
	return &Resolver{Store: st, Now: now, members: map[string]cached[[]Member]{}}
}

func fresh[V any](c *cached[V], now time.Time) bool { return c != nil && now.Before(c.until) }

// Org reads the organization; a stage with none gives ErrNotSetUp.
func (r *Resolver) Org(ctx context.Context) (Org, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fresh(r.org, r.Now()) {
		return r.org.value, nil
	}
	o, found, err := r.Store.GetOrg(ctx, DefaultOrg)
	if err != nil {
		return Org{}, err
	}
	if !found {
		return Org{}, ErrNotSetUp
	}
	r.org = &cached[Org]{value: o, until: r.Now().Add(CacheTTL)}
	return o, nil
}

func (r *Resolver) Tree(ctx context.Context) (Tree, error) {
	if _, err := r.Org(ctx); err != nil {
		return Tree{}, err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if fresh(r.tree, r.Now()) {
		return r.tree.value, nil
	}
	units, err := r.Store.ListUnits(ctx, DefaultOrg)
	if err != nil {
		return Tree{}, err
	}
	t := BuildTree(units)
	r.tree = &cached[Tree]{value: t, until: r.Now().Add(CacheTTL)}
	return t, nil
}

func (r *Resolver) Memberships(ctx context.Context, sub string) ([]Member, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if c, ok := r.members[sub]; ok && fresh(&c, r.Now()) {
		return c.value, nil
	}
	ms, err := r.Store.ListMemberships(ctx, sub)
	if err != nil {
		return nil, err
	}
	r.members[sub] = cached[[]Member]{value: ms, until: r.Now().Add(CacheTTL)}
	return ms, nil
}

// Mode reads the stage switch; a stage with no switch is off.
func (r *Resolver) Mode(ctx context.Context) (Mode, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if fresh(r.mode, r.Now()) {
		return r.mode.value, nil
	}
	m, found, err := r.Store.GetMode(ctx)
	if err != nil {
		return "", err
	}
	if !found {
		m = ModeOff
	}
	r.mode = &cached[Mode]{value: m, until: r.Now().Add(CacheTTL)}
	return m, nil
}

// Forget drops what this copy cached, after it wrote a change itself.
func (r *Resolver) Forget(subs ...string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tree, r.mode = nil, nil
	for _, s := range subs {
		delete(r.members, s)
	}
}

// Grip is one role of a person that holds on a unit: the role and the unit where it is held.
type Grip struct {
	Role Role
	From Unit
}

// RoleOn is the highest role a person holds on a unit: a role on any unit of its path counts.
func (r *Resolver) RoleOn(ctx context.Context, sub string, target Unit) (Grip, bool, error) {
	t, err := r.Tree(ctx)
	if err != nil {
		return Grip{}, false, err
	}
	ms, err := r.Memberships(ctx, sub)
	if err != nil {
		return Grip{}, false, err
	}
	g, ok := HighestRole(t, ms, target)
	return g, ok, nil
}

// HighestRole picks the highest role over memberships whose unit path is a prefix of the target's path.
func HighestRole(t Tree, ms []Member, target Unit) (Grip, bool) {
	best, found := Grip{}, false
	for _, m := range ms {
		u, ok := t.Unit(m.Unit)
		if !ok || !u.Covers(target) || m.Role.Rank() <= best.Role.Rank() {
			continue
		}
		best, found = Grip{Role: m.Role, From: u}, true
	}
	return best, found
}

// Reach is every unit where a person has a role, with its subtree.
func Reach(t Tree, ms []Member) map[string]bool {
	out := map[string]bool{}
	for _, m := range ms {
		if _, ok := t.Unit(m.Unit); !ok {
			continue
		}
		for _, u := range t.Subtree(m.Unit) {
			out[u.ID] = true
		}
	}
	return out
}
