package org

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var (
	ErrNoAdmin     = errors.New("no admin: add a person to approvers first")
	ErrCheckFailed = errors.New("the move check failed")
)

// ScientistLoses lists the calls any signed-in person may make today that need approve after the move.
var ScientistLoses = []string{
	"decideProposal: accept or reject an agent proposal (/proposals/{itemId}/decision)",
	"decideDataProposal: accept or reject a goal proposal (/datasets/{id}/proposals/{goal}/decision)",
	"startDatasetAction: start an action other than a data request (/datasets/{id}/actions/{actionId}/start)",
}

// ObjectRef names one dataset, program, model, memo or report.
type ObjectRef struct {
	Kind string
	ID   string
}

// PoolUser is one person of the stage's user pool, and whether the approvers group holds them.
type PoolUser struct {
	Sub      string
	Email    string
	Approver bool
}

// Channel is where a data request goes: copy, hand_off or webhook.
type Channel struct {
	Kind       string
	URL        string
	SecretName string
}

// Census is what the move reads: the objects in the state table, the catalog ids, the pool and each dataset's data owner channel.
type Census struct {
	Objects  []ObjectRef
	Catalog  []ObjectRef
	Pool     []PoolUser
	Channels map[string]Channel
}

// Plan is every record the move writes, and what the dry run prints.
type Plan struct {
	Org         Org
	Root        Unit
	Owners      []Owner
	Members     []Member
	People      []Person
	RootChannel Channel
	Overrides   []string
	Admins      []string
	Scientists  []string
}

// PlanRootMove plans the one-time move of a deployment into one root unit; it refuses an empty approvers group and a catalog id with no object.
func PlanRootMove(c Census, name string, now time.Time) (Plan, error) {
	if !slices.ContainsFunc(c.Pool, func(u PoolUser) bool { return u.Approver }) {
		return Plan{}, ErrNoAdmin
	}
	if gap := missingFromObjects(c); len(gap) > 0 {
		return Plan{}, fmt.Errorf("%w: catalog ids with no object: %s", ErrCheckFailed, strings.Join(gap, ", "))
	}
	root := Unit{ID: RootUnit, Org: DefaultOrg, Path: []string{RootUnit}, Name: cmp.Or(name, "Your organization"), Kind: "organization", Rev: 1}
	p := Plan{Org: Org{ID: DefaultOrg, Name: root.Name, Root: RootUnit, HashKey: "default", Created: now.UTC()}, Root: root}
	for _, o := range sortedObjects(c.Objects) {
		p.Owners = append(p.Owners, Owner{Kind: o.Kind, ID: o.ID, Unit: RootUnit, At: now.UTC()})
	}
	for _, u := range c.Pool {
		role, list := Scientist, &p.Scientists
		if u.Approver {
			role, list = Admin, &p.Admins
		}
		*list = append(*list, cmp.Or(u.Email, u.Sub))
		p.People = append(p.People, Person{Sub: u.Sub, Email: u.Email})
		p.Members = append(p.Members, Member{Sub: u.Sub, Unit: RootUnit, Role: role, Email: u.Email, By: "orgmove", At: now.UTC()})
	}
	p.RootChannel, p.Overrides = chooseRootChannel(c.Objects, c.Channels)
	root.SetChannel(&p.RootChannel)
	p.Root = root
	return p, nil
}

func sortedObjects(objs []ObjectRef) []ObjectRef {
	out := slices.Clone(objs)
	slices.SortFunc(out, func(a, b ObjectRef) int { return cmp.Or(cmp.Compare(a.Kind, b.Kind), cmp.Compare(a.ID, b.ID)) })
	return slices.Compact(out)
}

func missingFromObjects(c Census) []string {
	gap := []string{}
	for _, ref := range c.Catalog {
		if !slices.Contains(c.Objects, ref) {
			gap = append(gap, ref.Kind+" "+ref.ID)
		}
	}
	return gap
}

// chooseRootChannel gives the root the most common dataset channel (kind and URL); every dataset with another channel keeps it as an override.
func chooseRootChannel(objs []ObjectRef, channels map[string]Channel) (root Channel, overrides []string) {
	count, first, datasets := map[string]int{}, map[string]Channel{}, []string{}
	for _, o := range sortedObjects(objs) {
		if o.Kind != "dataset" {
			continue
		}
		ch := channelOf(channels, o.ID)
		datasets = append(datasets, o.ID)
		count[ch.Kind+" "+ch.URL]++
		if _, ok := first[ch.Kind+" "+ch.URL]; !ok {
			first[ch.Kind+" "+ch.URL] = ch
		}
	}
	best := "copy "
	for key, n := range count {
		if n > count[best] || n == count[best] && key < best {
			best = key
		}
	}
	overrides = []string{}
	for _, id := range datasets {
		if ch := channelOf(channels, id); ch.Kind+" "+ch.URL != best {
			overrides = append(overrides, fmt.Sprintf("%s: %s %s (root unit gets %s)", id, ch.Kind, ch.URL, strings.TrimSpace(best)))
		}
	}
	return cmp.Or(first[best], Channel{Kind: "copy"}), overrides
}

func channelOf(channels map[string]Channel, dataset string) Channel {
	if ch, ok := channels[dataset]; ok && ch.Kind != "" {
		return ch
	}
	return Channel{Kind: "copy"}
}

// MoveWriter writes each record only when it is absent; a record that is there gives ErrExists.
type MoveWriter interface {
	PutUnit(ctx context.Context, u Unit) error
	PutOwner(ctx context.Context, o Owner) error
	PutNewMember(ctx context.Context, m Member) error
	PutNewPerson(ctx context.Context, org string, p Person) error
	PutOrg(ctx context.Context, o Org) error
	PutNewMode(ctx context.Context, m Mode) error
	GetOwner(ctx context.Context, kind, id string) (Owner, bool, error)
	ListMemberships(ctx context.Context, sub string) ([]Member, error)
}

// Counts says how many records a move wrote and how many were already there.
type Counts struct {
	Written map[string]int
	Kept    map[string]int
}

func (c Counts) add(kind string, err error) error {
	switch {
	case errors.Is(err, ErrExists):
		c.Kept[kind]++
	case err != nil:
		return fmt.Errorf("write %s: %w", kind, err)
	default:
		c.Written[kind]++
	}
	return nil
}

// ApplyRootMove writes the plan with conditional writes only, checks it, and only then writes the organization and the stage switch.
func ApplyRootMove(ctx context.Context, w MoveWriter, p Plan) (Counts, error) {
	c := Counts{Written: map[string]int{}, Kept: map[string]int{}}
	if err := c.add("unit", w.PutUnit(ctx, p.Root)); err != nil {
		return c, err
	}
	for _, o := range p.Owners {
		if err := c.add("owner", w.PutOwner(ctx, o)); err != nil {
			return c, err
		}
	}
	for i := range p.Members {
		if err := c.add("person", w.PutNewPerson(ctx, DefaultOrg, p.People[i])); err != nil {
			return c, err
		}
		if err := c.add("member", w.PutNewMember(ctx, p.Members[i])); err != nil {
			return c, err
		}
	}
	if err := CheckRootMove(ctx, w, p); err != nil {
		return c, err
	}
	if err := c.add("org", w.PutOrg(ctx, p.Org)); err != nil {
		return c, err
	}
	return c, c.add("mode", w.PutNewMode(ctx, ModeLog))
}

// CheckRootMove fails with the missing ids when an object has no owner item or a pool user has no role.
func CheckRootMove(ctx context.Context, w MoveWriter, p Plan) error {
	missing := []string{}
	for _, o := range p.Owners {
		_, found, err := w.GetOwner(ctx, o.Kind, o.ID)
		if err != nil {
			return err
		}
		if !found {
			missing = append(missing, "owner of "+o.Kind+" "+o.ID)
		}
	}
	for _, m := range p.Members {
		ms, err := w.ListMemberships(ctx, m.Sub)
		if err != nil {
			return err
		}
		if !slices.ContainsFunc(ms, func(x Member) bool { return x.Unit == RootUnit }) {
			missing = append(missing, "role of "+cmp.Or(m.Email, m.Sub))
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf("%w: %s", ErrCheckFailed, strings.Join(missing, "; "))
	}
	return nil
}
