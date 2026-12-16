package access

import (
	"context"
	"fmt"
	"net/http"

	"go.yaml.in/yaml/v4"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// decideCreate applies the body id rule: append needs build on the owner, a new id needs build on the picked unit,
// and an id owned outside the person's reach answers 409 id_taken.
func (g *Guard) decideCreate(ctx context.Context, c *call, person string, r Ref) (refusal, err error) {
	o := Object{Kind: r.Kind, ID: r.ID}
	_, found, err := g.cfg.Decider.readOwner(ctx, o)
	if err != nil {
		return nil, err
	}
	if !found {
		return g.decideNew(ctx, c, person, r)
	}
	d, err := g.cfg.Decider.Decide(ctx, person, o, r.Right)
	if err != nil {
		return nil, err
	}
	if !d.Allow && d.Status == http.StatusNotFound {
		return fmt.Errorf("%s %s: %w", r.Kind, r.ID, org.ErrExists), nil
	}
	return refuse(d, o), nil
}

// decideNew checks the right on the unit a new object goes to, and keeps that unit for its owner item.
func (g *Guard) decideNew(ctx context.Context, c *call, person string, r Ref) (refusal, err error) {
	unit, refusal, err := g.pickUnit(ctx, person, r.Unit)
	if err != nil {
		return nil, err
	}
	c.created = &org.Owner{Kind: r.Kind, ID: r.ID, Unit: unit}
	if refusal != nil {
		return refusal, nil
	}
	return g.decideUnit(ctx, person, unit, r.Right)
}

// pickUnit is the unit the request names, or the person's only unit; the root stands in when neither holds,
// so that a new object still gets an owner in mode log.
func (g *Guard) pickUnit(ctx context.Context, person, named string) (unit string, refusal, err error) {
	if named != "" {
		return named, nil, nil
	}
	ms, err := g.cfg.Decider.Members(ctx, person)
	if err != nil {
		return "", nil, err
	}
	switch len(ms) {
	case 1:
		return ms[0].Unit, nil, nil
	case 0:
		return org.RootUnit, &org.ForbiddenError{Need: org.Build, Unit: org.RootUnit, UnitName: "this organization"}, nil
	}
	return org.RootUnit, &org.FieldError{Field: "unit", Reason: "is required: you have roles on more than one unit"}, nil
}

type specIDs struct {
	Program string            `yaml:"program"`
	Dataset string            `yaml:"dataset"`
	Joins   map[string]string `yaml:"joins"`
}

// decideSpec reads the program id and its input datasets from program.yaml: the program follows the body id rule,
// and each input needs use.
func (g *Guard) decideSpec(ctx context.Context, c *call, person string, r Ref) (refusal, err error) {
	var s specIDs
	if err := yaml.Unmarshal([]byte(r.ID), &s); err != nil || s.Program == "" {
		return &org.FieldError{Field: r.Field, Reason: "must name its program"}, nil
	}
	prog := r
	prog.ID, prog.Form = s.Program, FormCreate
	if refusal, err := g.decideCreate(ctx, c, person, prog); refusal != nil || err != nil {
		return refusal, err
	}
	inputs := []string{s.Dataset}
	for _, d := range s.Joins {
		inputs = append(inputs, d)
	}
	for _, d := range inputs {
		if d == "" {
			continue
		}
		if refusal, err := g.decideObject(ctx, person, Object{Kind: "dataset", ID: d}, Use); refusal != nil || err != nil {
			return refusal, err
		}
	}
	return nil, nil
}
