package orgtest

import (
	"context"
	"slices"
	"sync"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

// Records keeps grants, data requests, notices and unit budgets in memory, on top of a Mem for owner items.
type Records struct {
	*Mem
	mu           sync.Mutex
	Inbox        map[string][]org.InboxItem
	Notices      []org.Notice
	Budgets      map[string]org.Budget
	Reservations map[string]org.Reservation
}

func NewRecords(m *Mem) *Records {
	return &Records{Mem: m, Inbox: map[string][]org.InboxItem{}, Budgets: map[string]org.Budget{}, Reservations: map[string]org.Reservation{}}
}

func budgetKey(unit, kind, month string) string { return unit + "|" + kind + "|" + month }

func (r *Records) MoveOwner(_ context.Context, o org.Owner, from string) error {
	got, ok := r.Owners[ownerKey(o.Kind, o.ID)]
	if !ok || got.Unit != from {
		return org.ErrConflict
	}
	r.Owners[ownerKey(o.Kind, o.ID)] = o
	return nil
}

func (r *Records) SetSteward(ctx context.Context, o org.Owner) error {
	return r.MoveOwner(ctx, o, o.Unit)
}

func (r *Records) ListUnitObjects(_ context.Context, unit string) ([]org.Owner, error) {
	out := []org.Owner{}
	for _, o := range r.Owners {
		if o.Unit == unit {
			out = append(out, o)
		}
	}
	slices.SortFunc(out, func(a, b org.Owner) int { return compare(a.Kind+a.ID, b.Kind+b.ID) })
	return out, nil
}

func (r *Records) ListStewarded(_ context.Context, sub string) ([]org.Owner, error) {
	out := []org.Owner{}
	for _, o := range r.Owners {
		if o.Steward == sub {
			out = append(out, o)
		}
	}
	return out, nil
}

func (r *Records) ListUnitGrants(_ context.Context, unit string) ([]org.Grant, error) {
	out := []org.Grant{}
	for _, g := range r.Grants {
		if g.Unit == unit {
			out = append(out, g)
		}
	}
	return out, nil
}

func (r *Records) PutGrant(_ context.Context, g org.Grant) error {
	r.Grants = slices.DeleteFunc(r.Grants, func(x org.Grant) bool { return x.Kind == g.Kind && x.ID == g.ID && x.Unit == g.Unit })
	r.Grants = append(r.Grants, g)
	return nil
}

func (r *Records) DeleteGrant(_ context.Context, kind, id, unit string) error {
	n := len(r.Grants)
	r.Grants = slices.DeleteFunc(r.Grants, func(x org.Grant) bool { return x.Kind == kind && x.ID == id && x.Unit == unit })
	if len(r.Grants) == n {
		return org.ErrNotFound
	}
	return nil
}

func (r *Records) PutInbox(_ context.Context, it org.InboxItem) error {
	r.Inbox[it.Dataset] = append(r.Inbox[it.Dataset], it)
	return nil
}

func (r *Records) UpdateInbox(_ context.Context, it org.InboxItem) error {
	items := r.Inbox[it.Dataset]
	for i := range items {
		if items[i].Key == it.Key {
			items[i] = it
		}
	}
	return nil
}

func (r *Records) ListInbox(_ context.Context, dataset string) ([]org.InboxItem, error) {
	return slices.Clone(r.Inbox[dataset]), nil
}

func (r *Records) PutNotice(_ context.Context, n org.Notice) error {
	r.Notices = append(r.Notices, n)
	return nil
}

func (r *Records) ListNotices(_ context.Context, unit string) ([]org.Notice, error) {
	out := []org.Notice{}
	for _, n := range r.Notices {
		if n.Unit == unit {
			out = append(out, n)
		}
	}
	return out, nil
}

func (r *Records) ReadBudgets(_ context.Context, units []string, kind, month string) (map[string]org.Budget, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := map[string]org.Budget{}
	for _, u := range units {
		out[u] = r.Budgets[budgetKey(u, kind, month)]
	}
	return out, nil
}

// Reserve holds the lock over the check and the write, as the conditional transaction does.
func (r *Records) Reserve(_ context.Context, res org.Reservation) (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range res.Units {
		b := r.Budgets[budgetKey(u, res.Kind, res.Month)]
		if limit, ok := res.Limits[u]; ok && b.Spent+b.Reserved+res.Amount > limit+1e-9 {
			return u, nil
		}
	}
	for _, u := range res.Units {
		k := budgetKey(u, res.Kind, res.Month)
		b := r.Budgets[k]
		b.Reserved += res.Amount
		r.Budgets[k] = b
	}
	r.Reservations[res.ID] = res
	return "", nil
}

func (r *Records) close(id string, spent float64) {
	r.mu.Lock()
	defer r.mu.Unlock()
	res, ok := r.Reservations[id]
	if !ok {
		return
	}
	for _, u := range res.Units {
		k := budgetKey(u, res.Kind, res.Month)
		b := r.Budgets[k]
		b.Reserved -= res.Amount
		b.Spent += spent
		r.Budgets[k] = b
	}
	delete(r.Reservations, id)
}

func (r *Records) Settle(_ context.Context, id string, cost float64) error {
	r.close(id, cost)
	return nil
}

func (r *Records) Release(_ context.Context, id string) error {
	r.close(id, 0)
	return nil
}

func (r *Records) ListReservations(_ context.Context) ([]org.Reservation, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := []org.Reservation{}
	for _, res := range r.Reservations {
		out = append(out, res)
	}
	return out, nil
}

func (r *Records) AddSpend(_ context.Context, units []string, kind, month string, usd float64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range units {
		k := budgetKey(u, kind, month)
		b := r.Budgets[k]
		b.Spent += usd
		r.Budgets[k] = b
	}
	return nil
}
