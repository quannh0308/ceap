package org

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"time"
)

const (
	InboxOpen    = "open"
	NoticeGrant  = "grant_expiry"
	requestsTo   = "/programs/requests"
	inboxPerUnit = 200
)

// InboxItem is one data request on a dataset. It sits under the dataset, so it follows the dataset when it moves.
type InboxItem struct {
	Dataset    string
	Key        string
	NeedID     string
	What       string
	Status     string
	By         string
	At         time.Time
	Channel    string
	AnsweredBy string
	AnsweredAt time.Time
}

// Notice tells the admins of one unit about a grant that expires soon.
type Notice struct {
	Unit string
	Key  string
	Kind string
	Text string
	At   time.Time
}

type InboxStore interface {
	PutInbox(ctx context.Context, it InboxItem) error
	ListInbox(ctx context.Context, dataset string) ([]InboxItem, error)
	UpdateInbox(ctx context.Context, it InboxItem) error
	PutNotice(ctx context.Context, n Notice) error
	ListNotices(ctx context.Context, unit string) ([]Notice, error)
}

// InboxView is a person's Requests inbox: open data requests they may answer and notices for units they administer.
type InboxView struct {
	Requests []RequestView
	Notices  []Notice
}

// RequestView is one open request with the dataset's unit and why the person sees it.
type RequestView struct {
	InboxItem
	Unit     string
	UnitName string
	Steward  bool
}

// AddRequest writes a new open request into the dataset's inbox.
func (m *Manager) AddRequest(ctx context.Context, it InboxItem) error {
	r, err := m.records()
	if err != nil {
		return err
	}
	open, err := r.ListInbox(ctx, it.Dataset)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(open, func(o InboxItem) bool { return o.NeedID == it.NeedID && o.Status == InboxOpen }) {
		return nil
	}
	it.At = m.Now().UTC()
	it.Key = "T#" + it.At.Format(time.RFC3339Nano) + "#" + it.NeedID
	it.Status = InboxOpen
	return r.PutInbox(ctx, it)
}

// Inbox lists open requests on every dataset where the person holds approve or is the steward.
func (m *Manager) Inbox(ctx context.Context, sub string) (InboxView, error) {
	r, err := m.records()
	if err != nil {
		return InboxView{}, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return InboxView{}, err
	}
	ms, err := m.Resolver.Memberships(ctx, sub)
	if err != nil {
		return InboxView{}, err
	}
	datasets, err := m.answerable(ctx, r, t, ms, sub)
	if err != nil {
		return InboxView{}, err
	}
	out := InboxView{Requests: []RequestView{}, Notices: []Notice{}}
	for _, d := range datasets {
		items, err := r.ListInbox(ctx, d.ID)
		if err != nil {
			return InboxView{}, err
		}
		u, _ := t.Unit(d.Unit)
		for i := range items {
			if items[i].Status == InboxOpen {
				out.Requests = append(out.Requests, RequestView{InboxItem: items[i], Unit: u.ID, UnitName: u.Name, Steward: d.Steward == sub})
			}
		}
	}
	if out.Notices, err = m.notices(ctx, r, t, ms); err != nil {
		return InboxView{}, err
	}
	sort.Slice(out.Requests, func(i, j int) bool { return out.Requests[i].At.After(out.Requests[j].At) })
	return out, nil
}

// answerable is every dataset owned below a unit where the person holds approve, plus the datasets they steward.
func (m *Manager) answerable(ctx context.Context, r Records, t Tree, ms []Member, sub string) ([]Owner, error) {
	seen, out := map[string]bool{}, []Owner{}
	add := func(o Owner) {
		if o.Kind == "dataset" && !seen[o.ID] {
			seen[o.ID] = true
			out = append(out, o)
		}
	}
	for _, u := range unitsHolding(t, ms, Approve) {
		objs, err := r.ListUnitObjects(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		for _, o := range objs {
			add(o)
		}
	}
	stewarded, err := r.ListStewarded(ctx, sub)
	if err != nil {
		return nil, err
	}
	for _, o := range stewarded {
		add(o)
	}
	return out, nil
}

// unitsHolding is every unit where a role of the person holds a right: the units of the role and their subtrees.
func unitsHolding(t Tree, ms []Member, right Right) []Unit {
	seen, out := map[string]bool{}, []Unit{}
	for _, mb := range ms {
		if !Holds(mb.Role, right) {
			continue
		}
		for _, u := range t.Subtree(mb.Unit) {
			if !seen[u.ID] && len(out) < inboxPerUnit {
				seen[u.ID] = true
				out = append(out, u)
			}
		}
	}
	return out
}

// notices lists the grant notices of the units a person administers: one per grant, even when the person
// administers both the giving and the receiving unit, and none for a grant that has already ended.
func (m *Manager) notices(ctx context.Context, r Records, t Tree, ms []Member) ([]Notice, error) {
	all := []Notice{}
	for _, u := range unitsHolding(t, ms, Administer) {
		ns, err := r.ListNotices(ctx, u.ID)
		if err != nil {
			return nil, err
		}
		all = append(all, ns...)
	}
	out, seen, live := []Notice{}, map[string]bool{}, liveCache{}
	for _, n := range all {
		if seen[n.Text] {
			continue
		}
		seen[n.Text] = true
		keep, err := live.keeps(ctx, r, t, n, m.Now())
		if err != nil {
			return nil, err
		}
		if keep {
			out = append(out, n)
		}
	}
	return out, nil
}

// liveCache holds, per receiving unit, the grants that have not ended.
type liveCache map[string]map[string]bool

func (c liveCache) keeps(ctx context.Context, r Records, t Tree, n Notice, now time.Time) (bool, error) {
	unit, grant, ok := noticeGrant(t, n)
	if !ok {
		return true, nil
	}
	if c[unit] == nil {
		live, err := liveGrants(ctx, r, unit, now)
		if err != nil {
			return false, err
		}
		c[unit] = live
	}
	return c[unit][grant], nil
}

var noticeText = regexp.MustCompile(`^The \w+ grant of (.+) on the (\w+) (\S+) expires on (\d{4}-\d{2}-\d{2});`)

// noticeGrant reads the grant a notice is about from its text, which every notice has, older ones included.
func noticeGrant(t Tree, n Notice) (unit, grant string, ok bool) {
	g := noticeText.FindStringSubmatch(n.Text)
	if n.Kind != NoticeGrant || g == nil {
		return "", "", false
	}
	for _, u := range t.Subtree(RootUnit) {
		if u.Name == g[1] {
			return u.ID, g[2] + "#" + g[3] + "#" + g[4], true
		}
	}
	return "", "", false
}

func liveGrants(ctx context.Context, r Records, unit string, now time.Time) (map[string]bool, error) {
	gs, err := r.ListUnitGrants(ctx, unit)
	if err != nil {
		return nil, err
	}
	out := map[string]bool{}
	for _, g := range gs {
		if now.Before(g.Expires) {
			out[g.Kind+"#"+g.ID+"#"+g.Expires.UTC().Format(time.DateOnly)] = true
		}
	}
	return out, nil
}

// CheckAnswer lets an approver of the dataset's unit or its steward answer a request.
func (m *Manager) CheckAnswer(ctx context.Context, sub, dataset string) error {
	o, u, err := m.readOwner(ctx, "dataset", dataset)
	if err != nil {
		return err
	}
	if o.Steward != "" && o.Steward == sub {
		return nil
	}
	_, err = m.authorize(ctx, sub, u, Approve)
	return err
}

// CloseRequest records the answer on the open request of a need and writes an audit entry naming who answered.
func (m *Manager) CloseRequest(ctx context.Context, sub, dataset, needID, status string) (InboxItem, error) {
	r, err := m.records()
	if err != nil {
		return InboxItem{}, err
	}
	items, err := r.ListInbox(ctx, dataset)
	if err != nil {
		return InboxItem{}, err
	}
	i := slices.IndexFunc(items, func(it InboxItem) bool { return it.NeedID == needID && it.Status == InboxOpen })
	if i < 0 {
		return InboxItem{}, fmt.Errorf("open request on %s for %s: %w", dataset, needID, ErrNotFound)
	}
	it := items[i]
	it.Status, it.AnsweredBy, it.AnsweredAt = status, sub, m.Now().UTC()
	if err := r.UpdateInbox(ctx, it); err != nil {
		return InboxItem{}, err
	}
	o, _, err := m.readOwner(ctx, "dataset", dataset)
	if err != nil {
		return InboxItem{}, err
	}
	text := fmt.Sprintf("Answered the data request %s on %s: %s", needID, dataset, status)
	return it, m.recordObject(ctx, sub, o.Unit, "need.answer."+status, text, o, requestsTo)
}

// NearestChannel is the delivery channel of the dataset's unit, or of the nearest unit above it that sets one.
func (m *Manager) NearestChannel(ctx context.Context, dataset string) (*Channel, Unit, error) {
	if m == nil || m.Records == nil {
		return nil, Unit{}, nil
	}
	o, found, err := m.Records.GetOwner(ctx, "dataset", dataset)
	if err != nil || !found {
		return nil, Unit{}, err
	}
	t, err := m.Resolver.Tree(ctx)
	if err != nil {
		return nil, Unit{}, err
	}
	path := pathOf(t, o.Unit)
	for i := len(path) - 1; i >= 0; i-- {
		if ch := path[i].Channel(); ch != nil {
			return ch, path[i], nil
		}
	}
	root, _ := t.Unit(RootUnit)
	return nil, root, nil
}

// SetChannel sets the one delivery channel of a unit's requests; it holds on the subtree unless a lower unit sets its own.
func (m *Manager) SetChannel(ctx context.Context, sub, unitID string, ch *Channel) (Unit, error) {
	_, u, err := m.unitOf(ctx, unitID)
	if err != nil {
		return Unit{}, err
	}
	if _, err := m.authorize(ctx, sub, u, Administer); err != nil {
		return Unit{}, err
	}
	next := u
	next.SetChannel(ch)
	next.Rev = u.Rev + 1
	if err := m.Store.SaveUnits(ctx, []Unit{next}); err != nil {
		return Unit{}, err
	}
	m.Resolver.Forget()
	kind := "none"
	if ch != nil {
		kind = ch.Kind
	}
	return next, m.record(ctx, sub, u.ID, "unit.channel", "Set the data request channel of "+u.Name+" to "+kind, next)
}
