package access

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// Reach filters what one principal may see: a person by their roles, or a unit when the system works for one of its objects.
// The zero Reach is the system path and keeps everything.
type Reach struct {
	d       *Decider
	who     string
	members []org.Member
	mode    org.Mode
	within  string
	log     *slog.Logger
}

// SystemReach keeps everything; jobs and the move tool read the catalog with it.
var SystemReach = Reach{}

type reachKey struct{}

// WithReach carries a person's reach to the handlers, so that every list and catalog read can take it.
func WithReach(ctx context.Context, r Reach) context.Context {
	return context.WithValue(ctx, reachKey{}, r)
}

// ReachOf is the reach the guard put on the call; a call that did not pass the guard runs as the system.
func ReachOf(ctx context.Context) Reach {
	r, _ := ctx.Value(reachKey{}).(Reach)
	return r
}

// Mode reads the stage switch; a stage with no organization is off.
func (d *Decider) Mode(ctx context.Context) (org.Mode, error) {
	if d == nil || d.Resolver == nil {
		return org.ModeOff, nil
	}
	if _, err := d.Resolver.Org(ctx); errors.Is(err, org.ErrNotSetUp) {
		return org.ModeOff, nil
	} else if err != nil {
		return "", err
	}
	return d.Resolver.Mode(ctx)
}

// InReach is a person's reach: every object owned in the subtree of a unit where they have a role, and every object
// granted to such a unit or to a unit above it.
func (d *Decider) InReach(person string, mode org.Mode, log *slog.Logger) Reach {
	return Reach{d: d, who: person, mode: mode, log: logOr(log)}
}

// ObjectReach is the reach of the unit that owns an object, for work the system does on that object, such as mining
// a dataset's questions. An object with no owner item works with the reach of the root unit.
func (d *Decider) ObjectReach(ctx context.Context, obj Object) (Reach, error) {
	if d == nil {
		return Reach{}, nil
	}
	mode, err := d.Mode(ctx)
	if err != nil || mode == org.ModeOff {
		return Reach{}, err
	}
	owner, found, err := d.readOwner(ctx, obj)
	if err != nil {
		return Reach{}, err
	}
	unit := owner.Unit
	if !found {
		unit = org.RootUnit
	}
	ms := []org.Member{{Sub: "unit:" + unit, Unit: unit, Role: org.Scientist}}
	return Reach{d: d, who: "unit:" + unit, members: ms, mode: mode, log: slog.Default()}, nil
}

func logOr(l *slog.Logger) *slog.Logger {
	if l == nil {
		return slog.Default()
	}
	return l
}

// System says the reach keeps everything: the system path, or a stage in mode off with no unit asked for.
func (r Reach) System() bool { return r.d == nil || r.mode == org.ModeOff && r.within == "" }

// Within limits the reach to one unit's subtree; a unit the person cannot reach answers not found.
func (r Reach) Within(ctx context.Context, unit string) (Reach, error) {
	if unit == "" {
		return r, nil
	}
	if r.d == nil {
		return r, &org.FieldError{Field: "unit", Reason: "needs an organization"}
	}
	t, err := r.d.Resolver.Tree(ctx)
	if errors.Is(err, org.ErrNotSetUp) {
		return r, &org.FieldError{Field: "unit", Reason: "needs an organization"}
	}
	if err != nil {
		return r, err
	}
	ms, err := r.memberships(ctx)
	if err != nil {
		return r, err
	}
	if _, ok := t.Unit(unit); !ok || r.mode != org.ModeOff && !org.Reach(t, ms)[unit] {
		r.shadow(ctx, "unit", Object{Kind: "unit", ID: unit}, org.Read)
		if r.mode == org.ModeOn || !ok {
			return r, fmt.Errorf("unit %s: %w", unit, org.ErrNotFound)
		}
	}
	r.within = unit
	return r, nil
}

func (r Reach) memberships(ctx context.Context) ([]org.Member, error) {
	if r.members != nil {
		return r.members, nil
	}
	return r.d.Members(ctx, r.who)
}

// Decide answers whether the principal holds a right on an object, through a role or a grant.
func (r Reach) Decide(ctx context.Context, obj Object, right org.Right) (Decision, error) {
	if r.d == nil {
		return Decision{Allow: true, Need: right}, nil
	}
	ms, err := r.memberships(ctx)
	if err != nil {
		return Decision{}, err
	}
	if obj == Root {
		return r.d.decideRoot(ctx, ms, right)
	}
	return r.d.decideFor(ctx, ms, obj, right)
}

// decideRoot allows an object of the organization itself, such as an app's proposal, through a role on the root unit.
func (d *Decider) decideRoot(ctx context.Context, ms []org.Member, right org.Right) (Decision, error) {
	t, err := d.Resolver.Tree(ctx)
	if err != nil {
		return Decision{}, err
	}
	root, _ := t.Unit(org.RootUnit)
	g, ok := org.HighestRole(t, ms, root)
	if ok && org.Holds(g.Role, right) {
		return Decision{Allow: true, Need: right, Owner: root}, nil
	}
	return Decision{Status: http.StatusNotFound, Need: right, Owner: root}, nil
}

// Keeps says whether a list or a catalog read keeps an object. In mode log it keeps the object and logs what mode on
// would drop; the unit filter applies in every mode.
func (r Reach) Keeps(ctx context.Context, op string, obj Object, right org.Right) (bool, error) {
	if r.System() {
		return true, nil
	}
	if ok, err := r.inUnit(ctx, obj); err != nil || !ok {
		return false, err
	}
	if r.mode == org.ModeOff {
		return true, nil
	}
	d, err := r.Decide(ctx, obj, right)
	if err != nil {
		return false, err
	}
	if d.Allow {
		return true, nil
	}
	r.shadow(ctx, op, obj, right)
	return r.mode != org.ModeOn, nil
}

func (r Reach) inUnit(ctx context.Context, obj Object) (bool, error) {
	if r.within == "" {
		return true, nil
	}
	owner, found, err := r.d.readOwner(ctx, obj)
	if err != nil || !found {
		return false, err
	}
	t, err := r.d.Resolver.Tree(ctx)
	if err != nil {
		return false, err
	}
	top, ok1 := t.Unit(r.within)
	u, ok2 := t.Unit(owner.Unit)
	return ok1 && ok2 && top.Covers(u), nil
}

func (r Reach) shadow(ctx context.Context, op string, obj Object, right org.Right) {
	event := shadowEvent(r.mode)
	r.log.InfoContext(ctx, event, "operation", op, "person", r.who, "object", obj.Kind+":"+obj.ID, "right", string(right),
		"status", http.StatusNotFound, "inList", true)
}

// Keep drops the items the reach does not keep, in their order.
func Keep[T any](ctx context.Context, r Reach, op string, right org.Right, items []T, of func(*T) Object) ([]T, error) {
	if r.System() {
		return items, nil
	}
	out := make([]T, 0, len(items))
	for i := range items {
		ok, err := r.Keeps(ctx, op, of(&items[i]), right)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", op, err)
		}
		if ok {
			out = append(out, items[i])
		}
	}
	return out, nil
}

// Linkable says whether mining may join a dataset of another unit on a column: a use grant, and joinHashed when the
// column is a hashed personal key. A dataset the reach holds through a role links on any column.
func (r Reach) Linkable(ctx context.Context, dataset, column string) (bool, error) {
	if r.System() || r.mode == org.ModeOff || !strings.HasSuffix(column, "__h") {
		return true, nil
	}
	d, err := r.Decide(ctx, Object{Kind: "dataset", ID: dataset}, Use)
	if err != nil {
		return false, err
	}
	if !d.ViaGrant || d.JoinHashed {
		return true, nil
	}
	r.shadow(ctx, "link_hashed_key", Object{Kind: "dataset", ID: dataset}, Use)
	return r.mode != org.ModeOn, nil
}

// HidesPersonal says whether a response drops an object's personal fields: the reach holds it only through a grant.
// Mode log logs what mode on would hide and hides nothing.
func (r Reach) HidesPersonal(ctx context.Context, obj Object) (bool, error) {
	if r.System() || r.mode == org.ModeOff {
		return false, nil
	}
	d, err := r.Decide(ctx, obj, org.Read)
	if err != nil || !d.Allow || !d.ViaGrant {
		return false, err
	}
	if r.mode != org.ModeOn {
		r.log.InfoContext(ctx, "personal_hidden_shadow", "person", r.who, "object", obj.Kind+":"+obj.ID)
	}
	return r.mode == org.ModeOn, nil
}

// Units names the units whose entries a read of the audit trail covers: the subtree of the unit asked for, or every
// unit in reach. all is true when the read covers the whole organization, so the caller can read the trail itself.
func (r Reach) Units(ctx context.Context) (units []string, all bool, err error) {
	if r.System() {
		return nil, true, nil
	}
	t, err := r.d.Resolver.Tree(ctx)
	if errors.Is(err, org.ErrNotSetUp) {
		return nil, true, nil
	}
	if err != nil {
		return nil, false, err
	}
	if r.within != "" {
		for _, u := range t.Subtree(r.within) {
			units = append(units, u.ID)
		}
		slices.Sort(units)
		return units, false, nil
	}
	if r.mode == org.ModeOff {
		return nil, true, nil
	}
	ms, err := r.memberships(ctx)
	if err != nil {
		return nil, false, err
	}
	reach := org.Reach(t, ms)
	if reach[org.RootUnit] {
		return nil, true, nil
	}
	for id := range reach {
		units = append(units, id)
	}
	slices.Sort(units)
	return units, false, nil
}

// OwnerUnit is the unit that owns an object now; an object with no owner item, or a stage with no units, is the root's.
func (d *Decider) OwnerUnit(ctx context.Context, obj Object) (string, error) {
	o, found, err := d.Owner(ctx, obj)
	if err != nil || !found {
		return org.RootUnit, err
	}
	return o.Unit, nil
}

// Owner reads an object's owner item through the 60-second cache; a stage with no units has none.
func (d *Decider) Owner(ctx context.Context, obj Object) (org.Owner, bool, error) {
	if d == nil || d.Records == nil {
		return org.Owner{}, false, nil
	}
	return d.readOwner(ctx, obj)
}
