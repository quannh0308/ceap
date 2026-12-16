package access

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

var objectKinds = map[string]bool{"dataset": true, "program": true, "model": true, "memo": true, "report": true, "source": true}

// decideRef answers one declared object: a refusal (404, 403, 409, 401 or 400), nil to allow, or a read error.
func (g *Guard) decideRef(ctx context.Context, c *call, person string, r Ref) (refusal, err error) {
	if person == "" {
		return org.ErrNoPerson, nil
	}
	switch r.Kind {
	case "self":
		return nil, nil
	case "signed_in", "list":
		return g.decideMember(ctx, person)
	case "org":
		return g.decideRoot(ctx, person, r.Right)
	case "unit":
		return g.decideUnit(ctx, person, r.ID, r.Right)
	}
	switch r.Form {
	case FormNew:
		return g.decideNew(ctx, c, person, r)
	case FormSpec:
		return g.decideSpec(ctx, c, person, r)
	}
	if r.ID == "" {
		return &org.FieldError{Field: r.Field, Reason: "is required"}, nil
	}
	if r.Form == FormCreate {
		return g.decideCreate(ctx, c, person, r)
	}
	objs, err := g.objectsOf(ctx, r)
	if err != nil || len(objs) == 0 {
		return fmt.Errorf("%s %s: %w", r.Kind, r.ID, org.ErrNotFound), err
	}
	for _, o := range objs {
		if refusal, err := g.decideObject(ctx, person, o, r.Right); refusal != nil || err != nil {
			return refusal, err
		}
	}
	return nil, nil
}

func (g *Guard) objectsOf(ctx context.Context, r Ref) ([]Object, error) {
	switch {
	case objectKinds[r.Kind]:
		return []Object{{Kind: r.Kind, ID: r.ID}}, nil
	case r.Kind == "family":
		return []Object{{Kind: "dataset", ID: r.ID}}, nil
	case g.cfg.Parents == nil:
		return nil, nil
	}
	return g.cfg.Parents.ObjectsOf(ctx, r.Kind, r.ID)
}

// Root stands for the root unit where a child record names no object, such as a pin that reads no dataset.
var Root = Object{Kind: "org"}

func (g *Guard) decideObject(ctx context.Context, person string, o Object, right org.Right) (refusal, err error) {
	if o == Root {
		return g.decideRoot(ctx, person, right)
	}
	if right == ApproveRun {
		return g.decideRunApproval(ctx, person, o)
	}
	d, err := g.cfg.Decider.Decide(ctx, person, o, right)
	if err != nil {
		return nil, err
	}
	return refuse(d, o), nil
}

func refuse(d Decision, o Object) error {
	switch {
	case d.Allow:
		return nil
	case d.Status == http.StatusForbidden:
		return &org.ForbiddenError{Need: d.Need, Unit: d.Owner.ID, UnitName: d.Owner.Name}
	}
	return fmt.Errorf("%s %s: %w", o.Kind, o.ID, org.ErrNotFound)
}

// decideRunApproval allows approve on the program's unit, or a listed approver with build there.
func (g *Guard) decideRunApproval(ctx context.Context, person string, o Object) (refusal, err error) {
	d, err := g.cfg.Decider.Decide(ctx, person, o, org.Approve)
	if err != nil || d.Allow {
		return nil, err
	}
	if d.Status == http.StatusForbidden {
		ok, err := g.listedBuilder(ctx, person, o)
		if err != nil || ok {
			return nil, err
		}
	}
	return refuse(d, o), nil
}

func (g *Guard) listedBuilder(ctx context.Context, person string, o Object) (bool, error) {
	if g.cfg.Listed == nil {
		return false, nil
	}
	listed, err := g.cfg.Listed.IsApprover(ctx, o.ID, person)
	if err != nil || !listed {
		return false, err
	}
	b, err := g.cfg.Decider.Decide(ctx, person, o, org.Build)
	return b.Allow, err
}

// AllowsRunApproval applies the run approval rule for an approval token's granter.
func (g *Guard) AllowsRunApproval(ctx context.Context, person, programID string) (bool, error) {
	refusal, err := g.decideRunApproval(ctx, person, Object{Kind: "program", ID: programID})
	return refusal == nil && err == nil, err
}

func (g *Guard) decideMember(ctx context.Context, person string) (refusal, err error) {
	ms, err := g.cfg.Decider.Members(ctx, person)
	if err != nil || len(ms) > 0 {
		return nil, err
	}
	return &org.ForbiddenError{Need: org.Read, Unit: org.RootUnit, UnitName: "this organization"}, nil
}

// decideUnit checks a right on a unit: roles on its path count, and a unit above a person's role may be read by name.
func (g *Guard) decideUnit(ctx context.Context, person, id string, right org.Right) (refusal, err error) {
	t, err := g.cfg.Decider.Resolver.Tree(ctx)
	if err != nil {
		return nil, err
	}
	u, ok := t.Unit(id)
	if !ok {
		return fmt.Errorf("unit %s: %w", id, org.ErrNotFound), nil
	}
	ms, err := g.cfg.Decider.Members(ctx, person)
	if err != nil {
		return nil, err
	}
	grip, found := org.HighestRole(t, ms, u)
	if found && org.Holds(grip.Role, right) {
		return nil, nil
	}
	above := isAbove(t, ms, u)
	switch {
	case found, above && right != org.Read:
		return &org.ForbiddenError{Need: right, Unit: u.ID, UnitName: u.Name}, nil
	case above:
		return nil, nil
	}
	return fmt.Errorf("unit %s: %w", id, org.ErrNotFound), nil
}

// decideRoot needs a role on the root unit itself: unlike a unit's name, an object of the root is not readable from below.
func (g *Guard) decideRoot(ctx context.Context, person string, right org.Right) (refusal, err error) {
	t, err := g.cfg.Decider.Resolver.Tree(ctx)
	if err != nil {
		return nil, err
	}
	root, ok := t.Unit(org.RootUnit)
	if !ok {
		return fmt.Errorf("unit %s: %w", org.RootUnit, org.ErrNotFound), nil
	}
	ms, err := g.cfg.Decider.Members(ctx, person)
	if err != nil {
		return nil, err
	}
	if grip, found := org.HighestRole(t, ms, root); found && org.Holds(grip.Role, right) {
		return nil, nil
	}
	return &org.ForbiddenError{Need: right, Unit: root.ID, UnitName: root.Name}, nil
}

func isAbove(t org.Tree, ms []org.Member, u org.Unit) bool {
	for _, m := range ms {
		if mu, ok := t.Unit(m.Unit); ok && u.Covers(mu) {
			return true
		}
	}
	return false
}

func statusOf(refusal error) int {
	var forbidden *org.ForbiddenError
	var field *org.FieldError
	switch {
	case errors.As(refusal, &forbidden):
		return http.StatusForbidden
	case errors.As(refusal, &field):
		return http.StatusBadRequest
	case errors.Is(refusal, org.ErrNoPerson):
		return http.StatusUnauthorized
	case errors.Is(refusal, org.ErrExists):
		return http.StatusConflict
	}
	return http.StatusNotFound
}

// RunApprovers answers the run approval rule where a token is issued or used: the run approver list in mode off,
// the list with a logged difference in mode log, and the rule in mode on.
func (g *Guard) RunApprovers() Listed { return runApprovers{g: g} }

type runApprovers struct{ g *Guard }

func (r runApprovers) IsApprover(ctx context.Context, programID, person string) (bool, error) {
	mode, err := r.g.mode(ctx)
	if err != nil {
		return false, err
	}
	listed := false
	if r.g.cfg.Listed != nil {
		if listed, err = r.g.cfg.Listed.IsApprover(ctx, programID, person); err != nil {
			return false, err
		}
	}
	if mode == org.ModeOff {
		return listed, nil
	}
	allowed, err := r.g.AllowsRunApproval(ctx, person, programID)
	if mode == org.ModeOn || err != nil {
		return allowed, err
	}
	if allowed != listed {
		r.g.cfg.Log.InfoContext(ctx, "access_run_approval_shadow", "program", programID, "person", person, "listed", listed, "rule", allowed)
	}
	return listed, nil
}
