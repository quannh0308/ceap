// Package access decides whether a person may act on an object, from the object's owning unit, the person's roles and the object's grants.
package access

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// Use is the right to read an object as an input of a job; only a use grant or a role gives it.
const Use org.Right = "use"

// Object is a dataset, program, model, memo or report, named by its kind and id.
type Object struct {
	Kind string
	ID   string
}

// Key is the object's own partition key, under which its owner item sits.
func (o Object) Key() string { return strings.ToUpper(o.Kind) + "#" + o.ID }

// Records reads the owner item and the grants of one object.
type Records interface {
	GetOwner(ctx context.Context, kind, id string) (org.Owner, bool, error)
	ListGrants(ctx context.Context, kind, id string) ([]org.Grant, error)
}

// Decision is the answer: allow, or refuse with 404 outside reach and 403 inside it.
type Decision struct {
	Allow      bool
	ViaGrant   bool
	JoinHashed bool
	Status     int
	Need       org.Right
	Owner      org.Unit
}

type entry[V any] struct {
	value V
	until time.Time
}

// Decider reads owner items and grants, each kept for 60 seconds, and the roles through the resolver.
type Decider struct {
	Resolver *org.Resolver
	Records  Records
	Now      func() time.Time
	Fixed    map[string][]org.Member

	mu     sync.Mutex
	owners map[string]entry[org.Owner]
	grants map[string]entry[[]org.Grant]
}

func NewDecider(r *org.Resolver, rec Records, now func() time.Time) *Decider {
	if now == nil {
		now = time.Now
	}
	return &Decider{Resolver: r, Records: rec, Now: now, owners: map[string]entry[org.Owner]{}, grants: map[string]entry[[]org.Grant]{}}
}

// Decide answers whether a person may use a right on an object.
func (d *Decider) Decide(ctx context.Context, person string, obj Object, right org.Right) (Decision, error) {
	ms, err := d.Members(ctx, person)
	if err != nil {
		return Decision{}, err
	}
	return d.decideFor(ctx, ms, obj, right)
}

func (d *Decider) decideFor(ctx context.Context, ms []org.Member, obj Object, right org.Right) (Decision, error) {
	owner, found, err := d.readOwner(ctx, obj)
	if err != nil || !found {
		return Decision{Status: http.StatusNotFound, Need: right}, err
	}
	t, err := d.Resolver.Tree(ctx)
	if err != nil {
		return Decision{}, err
	}
	unit, ok := t.Unit(owner.Unit)
	if !ok {
		return Decision{Status: http.StatusNotFound, Need: right}, nil
	}
	out := Decision{Need: right, Owner: unit}
	g, hasRole := org.HighestRole(t, ms, unit)
	if hasRole && (org.Holds(g.Role, right) || right == Use && org.Holds(g.Role, org.Build)) {
		out.Allow = true
		return out, nil
	}
	level, granted, err := d.grantLevel(ctx, t, ms, obj)
	if err != nil {
		return Decision{}, err
	}
	if granted && fits(level.Level, right) {
		out.Allow, out.ViaGrant, out.JoinHashed = true, true, level.JoinHashed
		return out, nil
	}
	out.Status = http.StatusNotFound
	if hasRole || granted {
		out.Status = http.StatusForbidden
	}
	return out, nil
}

// Members reads a person's roles; a fixed principal such as the agent has its roles set in code.
func (d *Decider) Members(ctx context.Context, person string) ([]org.Member, error) {
	if ms, ok := d.Fixed[person]; ok {
		return ms, nil
	}
	return d.Resolver.Memberships(ctx, person)
}

func fits(level string, right org.Right) bool {
	switch right {
	case org.Read, org.Analyse:
		return level == "read" || level == "use"
	case Use:
		return level == "use"
	}
	return false
}

// grantLevel finds the best live grant whose unit is on the path of a unit where the person has a role.
func (d *Decider) grantLevel(ctx context.Context, t org.Tree, ms []org.Member, obj Object) (best org.Grant, found bool, err error) {
	grants, err := d.readGrants(ctx, obj)
	if err != nil {
		return org.Grant{}, false, err
	}
	for _, gr := range grants {
		if !gr.Expires.IsZero() && !d.Now().Before(gr.Expires) {
			continue
		}
		if to, ok := t.Unit(gr.Unit); ok && reachesMember(t, ms, to) && better(gr, best, found) {
			best, found = gr, true
		}
	}
	return best, found, nil
}

func better(gr, best org.Grant, found bool) bool {
	switch {
	case !found:
		return true
	case gr.Level != best.Level:
		return gr.Level == "use"
	}
	return gr.JoinHashed && !best.JoinHashed
}

func reachesMember(t org.Tree, ms []org.Member, to org.Unit) bool {
	for _, m := range ms {
		if u, ok := t.Unit(m.Unit); ok && to.Covers(u) {
			return true
		}
	}
	return false
}

func (d *Decider) readOwner(ctx context.Context, obj Object) (org.Owner, bool, error) {
	d.mu.Lock()
	e, ok := d.owners[obj.Key()]
	d.mu.Unlock()
	if ok && d.Now().Before(e.until) {
		return e.value, e.value.Unit != "", nil
	}
	o, found, err := d.Records.GetOwner(ctx, obj.Kind, obj.ID)
	if err != nil {
		return org.Owner{}, false, fmt.Errorf("read owner of %s: %w", obj.Key(), err)
	}
	d.mu.Lock()
	d.owners[obj.Key()] = entry[org.Owner]{value: o, until: d.Now().Add(org.CacheTTL)}
	d.mu.Unlock()
	return o, found, nil
}

func (d *Decider) remember(o org.Owner) {
	d.mu.Lock()
	d.owners[Object{Kind: o.Kind, ID: o.ID}.Key()] = entry[org.Owner]{value: o, until: d.Now().Add(org.CacheTTL)}
	d.mu.Unlock()
}

func (d *Decider) readGrants(ctx context.Context, obj Object) ([]org.Grant, error) {
	d.mu.Lock()
	e, ok := d.grants[obj.Key()]
	d.mu.Unlock()
	if ok && d.Now().Before(e.until) {
		return e.value, nil
	}
	gs, err := d.Records.ListGrants(ctx, obj.Kind, obj.ID)
	if err != nil {
		return nil, fmt.Errorf("read grants of %s: %w", obj.Key(), err)
	}
	d.mu.Lock()
	d.grants[obj.Key()] = entry[[]org.Grant]{value: gs, until: d.Now().Add(org.CacheTTL)}
	d.mu.Unlock()
	return gs, nil
}
