package org

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const maxIDLen = 38

var idChars = regexp.MustCompile(`[^a-z0-9]+`)

// Tree is every unit of one organization, read in one query.
type Tree struct {
	byID     map[string]Unit
	children map[string][]string
}

func BuildTree(units []Unit) Tree {
	t := Tree{byID: map[string]Unit{}, children: map[string][]string{}}
	for _, u := range units {
		t.byID[u.ID] = u
		if u.Parent != "" {
			t.children[u.Parent] = append(t.children[u.Parent], u.ID)
		}
	}
	for _, ids := range t.children {
		slices.Sort(ids)
	}
	return t
}

func (t Tree) Unit(id string) (Unit, bool) {
	u, ok := t.byID[id]
	return u, ok
}

func (t Tree) Len() int { return len(t.byID) }

func (t Tree) Children(id string) []Unit {
	out := make([]Unit, 0, len(t.children[id]))
	for _, c := range t.children[id] {
		out = append(out, t.byID[c])
	}
	return out
}

// Subtree lists a unit and every unit below it, depth first, each parent before its children.
func (t Tree) Subtree(id string) []Unit {
	u, ok := t.byID[id]
	if !ok {
		return nil
	}
	out := []Unit{u}
	for _, c := range t.children[id] {
		out = append(out, t.Subtree(c)...)
	}
	return out
}

// Ancestors lists the units above a unit, root first.
func (t Tree) Ancestors(id string) []Unit {
	u, ok := t.byID[id]
	if !ok {
		return nil
	}
	out := []Unit{}
	for _, a := range u.Path[:len(u.Path)-1] {
		if p, ok := t.byID[a]; ok {
			out = append(out, p)
		}
	}
	return out
}

// Names is the path of a unit as names, for example "Example Group > Retail".
func (t Tree) Names(id string) string {
	u, ok := t.byID[id]
	if !ok {
		return id
	}
	names := make([]string, 0, len(u.Path))
	for _, a := range u.Path {
		names = append(names, t.byID[a].Name)
	}
	return strings.Join(names, " > ")
}

func checkLabels(name, kind string) error {
	if n := utf8.RuneCountInString(strings.TrimSpace(name)); n == 0 || n > MaxNameLen {
		return &FieldError{Field: "name", Reason: fmt.Sprintf("must be 1 to %d characters", MaxNameLen)}
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(kind)); n == 0 || n > MaxKindLen {
		return &FieldError{Field: "kind", Reason: fmt.Sprintf("must be 1 to %d characters", MaxKindLen)}
	}
	return nil
}

func (t Tree) checkSiblingName(parent, name, except string) error {
	for _, c := range t.Children(parent) {
		if c.ID != except && strings.EqualFold(c.Name, strings.TrimSpace(name)) {
			return fmt.Errorf("%w: %q is already a unit below %s", ErrNameTaken, c.Name, t.byID[parent].Name)
		}
	}
	return nil
}

// PlanAdd checks a new unit below a parent and returns it with a free id.
func (t Tree) PlanAdd(parent, name, kind string) (Unit, error) {
	p, ok := t.byID[parent]
	if !ok {
		return Unit{}, fmt.Errorf("unit %s: %w", parent, ErrNotFound)
	}
	if err := checkLabels(name, kind); err != nil {
		return Unit{}, err
	}
	if p.Depth() >= MaxDepth {
		return Unit{}, fmt.Errorf("%w: a tree has at most %d levels", ErrTooDeep, MaxDepth)
	}
	if err := t.checkSiblingName(parent, name, ""); err != nil {
		return Unit{}, err
	}
	id := t.freeID(name)
	return Unit{ID: id, Org: p.Org, Parent: p.ID, Path: append(slices.Clone(p.Path), id), Name: strings.TrimSpace(name), Kind: strings.TrimSpace(kind), Rev: 1}, nil
}

func (t Tree) freeID(name string) string {
	base := "u_" + strings.Trim(idChars.ReplaceAllString(strings.ToLower(name), "_"), "_")
	base = strings.TrimRight(base[:min(len(base), maxIDLen-3)], "_")
	if base == "u" {
		base = "u_unit"
	}
	id := base
	for n := 2; ; n++ {
		if _, taken := t.byID[id]; !taken {
			return id
		}
		id = fmt.Sprintf("%s_%d", base, n)
	}
}

// PlanRename checks a new name or kind for a unit; an empty value keeps the old one.
func (t Tree) PlanRename(id, name, kind string) (Unit, error) {
	u, ok := t.byID[id]
	if !ok {
		return Unit{}, fmt.Errorf("unit %s: %w", id, ErrNotFound)
	}
	u.Name, u.Kind = cmpOr(strings.TrimSpace(name), u.Name), cmpOr(strings.TrimSpace(kind), u.Kind)
	if err := checkLabels(u.Name, u.Kind); err != nil {
		return Unit{}, err
	}
	if err := t.checkSiblingName(u.Parent, u.Name, u.ID); err != nil {
		return Unit{}, err
	}
	u.Rev++
	return u, nil
}

// CheckRemove refuses to remove the root, or a unit with a child, a member or an object.
func (t Tree) CheckRemove(id string, members, objects int) error {
	u, ok := t.byID[id]
	switch {
	case !ok:
		return fmt.Errorf("unit %s: %w", id, ErrNotFound)
	case u.Parent == "":
		return fmt.Errorf("%w: the organization itself cannot be removed", ErrNotEmpty)
	case len(t.children[id]) > 0:
		return fmt.Errorf("%w: %s has %d units below it; remove or move them first", ErrNotEmpty, u.Name, len(t.children[id]))
	case members > 0:
		return fmt.Errorf("%w: %s has %d members; remove their roles first", ErrNotEmpty, u.Name, members)
	case objects > 0:
		return fmt.Errorf("%w: %s owns %d objects; move them first", ErrNotEmpty, u.Name, objects)
	}
	return nil
}

// PlanMove returns every unit of the moved subtree with its new path and next rev.
func (t Tree) PlanMove(id, parent string) ([]Unit, error) {
	u, ok := t.byID[id]
	p, pok := t.byID[parent]
	switch {
	case !ok || !pok:
		return nil, fmt.Errorf("unit %s or %s: %w", id, parent, ErrNotFound)
	case u.Parent == "":
		return nil, &FieldError{Field: "id", Reason: "the organization itself cannot move"}
	case u.Covers(p):
		return nil, &FieldError{Field: "parent", Reason: "a unit cannot move below itself"}
	case u.Parent == parent:
		return nil, &FieldError{Field: "parent", Reason: "the unit is already there"}
	}
	sub := t.Subtree(id)
	if len(sub) > MaxMoveUnits {
		return nil, fmt.Errorf("%w: %d units move together, at most %d can", ErrMoveTooLarge, len(sub), MaxMoveUnits)
	}
	if err := t.checkSiblingName(parent, u.Name, ""); err != nil {
		return nil, err
	}
	return reroot(sub, u, p)
}

func reroot(sub []Unit, u, p Unit) ([]Unit, error) {
	cut := len(u.Path) - 1
	out := make([]Unit, 0, len(sub))
	for _, s := range sub {
		s.Path = append(slices.Clone(p.Path), s.Path[cut:]...)
		if s.Depth() > MaxDepth {
			return nil, fmt.Errorf("%w: %s would sit at level %d, at most %d", ErrTooDeep, s.Name, s.Depth(), MaxDepth)
		}
		s.Rev++
		out = append(out, s)
	}
	out[0].Parent = p.ID
	return out, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
