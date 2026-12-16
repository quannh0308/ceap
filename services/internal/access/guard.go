package access

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/quannh0308/ceap/services/internal/api/gen"
	"github.com/quannh0308/ceap/services/internal/org"
)

// ApproveRun is the run approval rule: approve on the program's unit, or a place on its run approver list with build there.
const ApproveRun org.Right = "approve_run"

// Guarded is a server whose every person-facing method passes the guard; only Wrap makes one.
type Guarded interface {
	gen.StrictServerInterface
	guarded()
}

// Parents finds the objects that own a child record: a run's program, a pin's datasets, a connector run's dataset.
type Parents interface {
	ObjectsOf(ctx context.Context, kind, id string) ([]Object, error)
}

// Listed reads a program's run approver list.
type Listed interface {
	IsApprover(ctx context.Context, programID, person string) (bool, error)
}

// Owners writes the owner item of a new object.
type Owners interface {
	PutOwner(ctx context.Context, o org.Owner) error
}

// Config is what the guard reads; a config without a Decider runs in mode off.
type Config struct {
	Decider *Decider
	Owners  Owners
	Parents Parents
	Listed  Listed
	Person  func(context.Context) string
	Log     *slog.Logger
}

// Guard implements every operation: it decides on the declared objects, then calls the inner server.
type Guard struct {
	inner gen.StrictServerInterface
	cfg   Config
}

func (*Guard) guarded() {}

// Wrap puts the guard in front of a server.
func Wrap(inner gen.StrictServerInterface, cfg Config) Guarded {
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	if cfg.Person == nil {
		cfg.Person = func(context.Context) string { return "" }
	}
	return &Guard{inner: inner, cfg: cfg}
}

// Ref is one object an operation acts on, as its declaration names it.
type Ref struct {
	Kind  string
	ID    string
	Right org.Right
	Unit  string
	Field string
	Form  string
}

// Forms of a Ref beyond a plain object id.
const (
	FormCreate = "create"
	FormNew    = "new"
	FormSpec   = "spec"
)

type decidedKey struct{}

// Decided says the guard allowed this call in mode on, so a handler's own group check is no longer needed.
func Decided(ctx context.Context) bool {
	ok, _ := ctx.Value(decidedKey{}).(bool)
	return ok
}

type call struct {
	ctx     context.Context
	mode    org.Mode
	created *org.Owner
}

func (g *Guard) mode(ctx context.Context) (org.Mode, error) {
	if g.cfg.Decider == nil || g.cfg.Decider.Resolver == nil {
		return org.ModeOff, nil
	}
	if _, err := g.cfg.Decider.Resolver.Org(ctx); errors.Is(err, org.ErrNotSetUp) {
		return org.ModeOff, nil
	} else if err != nil {
		return "", err
	}
	return g.cfg.Decider.Resolver.Mode(ctx)
}

func (g *Guard) check(ctx context.Context, op string, refs ...Ref) (*call, error) {
	mode, err := g.mode(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the access mode: %w", err)
	}
	c := &call{ctx: ctx, mode: mode}
	if mode == org.ModeOff {
		return c, nil
	}
	person := g.cfg.Person(ctx)
	for _, r := range refs {
		refusal, err := g.decideRef(ctx, c, person, r)
		if err != nil && mode == org.ModeOn {
			return nil, err
		}
		if err != nil {
			g.cfg.Log.WarnContext(ctx, "access_check_failed", "operation", op, "person", person, "object", r.Kind+":"+r.ID, "error", err.Error())
			continue
		}
		if refusal == nil {
			continue
		}
		g.cfg.Log.InfoContext(ctx, shadowEvent(mode), "operation", op, "person", person, "object", r.Kind+":"+r.ID,
			"right", string(r.Right), "status", statusOf(refusal))
		if mode == org.ModeOn {
			return nil, refusal
		}
	}
	if mode == org.ModeOn {
		c.ctx = context.WithValue(ctx, decidedKey{}, true)
	}
	return c, nil
}

func shadowEvent(mode org.Mode) string {
	if mode == org.ModeOn {
		return "access_denied"
	}
	return "access_denied_shadow"
}

// own writes the owner item of an object the call created; a failure is logged, because the object already exists.
func (g *Guard) own(c *call, id string) {
	if c.created == nil || g.cfg.Owners == nil {
		return
	}
	o := *c.created
	if id != "" {
		o.ID = id
	}
	if o.ID == "" {
		return
	}
	o.At = time.Now().UTC()
	err := g.cfg.Owners.PutOwner(c.ctx, o)
	switch {
	case err == nil:
		g.cfg.Decider.remember(o)
	case !errors.Is(err, org.ErrExists):
		g.cfg.Log.ErrorContext(c.ctx, "owner_write_failed", "object", o.Kind+":"+o.ID, "unit", o.Unit, "error", err.Error())
	}
}

func text[B any](b *B, get func(*B) string) string {
	if b == nil {
		return ""
	}
	return get(b)
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}
