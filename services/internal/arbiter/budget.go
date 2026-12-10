package arbiter

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"time"

	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/store"
)

const (
	DayLayout          = "2006-01-02"
	BudgetTTL          = 8 * 24 * time.Hour
	DefaultPersonCap   = 1
	ReasonContention   = "contention"
	ReserveAttempts    = 3
	keyPersonPerDay    = "asks_per_person_per_day"
	keyOwnerPerDay     = "asks_per_owner_per_day"
	sharedBudgetPrefix = "BUDGET#shared#person:"
)

var (
	ErrContention   = errors.New("budget_contention")
	personChannels  = map[string]bool{"email": true, "sms": true, "push": true}
	errNoPersonKey  = errors.New("an ask has no person key")
	errUnknownStore = errors.New("budget store failed")
)

type BudgetKey struct {
	PK  string
	Cap int
}

type Reservation struct {
	Day    string
	Keys   []BudgetKey
	Action store.Action
}

type Outcome struct {
	OK     bool
	Full   string
	Exists bool
	Status string
}

type BudgetStore interface {
	Reserve(ctx context.Context, r Reservation) (Outcome, error)
	Defer(ctx context.Context, a store.Action) (Outcome, error)
}

type Pending struct {
	Action   store.Action
	Spec     program.Spec
	Priority int
}

type Decision struct {
	ActionID, Status, Full string
	Exists                 bool
}

func UTCDay(t time.Time) string { return t.UTC().Format(DayLayout) }

func readCap(spec program.Spec, key string, fallback int) (int, bool) {
	v, ok := spec.Arbitration.Budget[key]
	if !ok {
		return fallback, fallback > 0
	}
	return int(math.Floor(v)), true
}

func budgetKeys(p *Pending) []BudgetKey {
	var keys []BudgetKey
	person := p.Action.PersonKey
	if personChannels[p.Action.Channel] {
		limit, _ := readCap(p.Spec, keyPersonPerDay, DefaultPersonCap)
		keys = append(keys, BudgetKey{PK: sharedBudgetPrefix + person, Cap: limit})
	}
	if limit, ok := readCap(p.Spec, keyOwnerPerDay, 0); ok {
		keys = append(keys, BudgetKey{PK: fmt.Sprintf("BUDGET#%s#owner:%s", p.Action.ProgramID, person), Cap: limit})
	}
	return keys
}

func orderPending(actions []Pending) []Pending {
	sorted := make([]Pending, len(actions))
	copy(sorted, actions)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Priority != sorted[j].Priority {
			return sorted[i].Priority > sorted[j].Priority
		}
		return sorted[i].Action.EV > sorted[j].Action.EV
	})
	return sorted
}

func ArbitrateBatch(ctx context.Context, s BudgetStore, day string, actions []Pending) ([]Decision, error) {
	sorted := orderPending(actions)
	out := make([]Decision, len(sorted))
	for i := range sorted {
		d, err := arbitrateOne(ctx, s, day, &sorted[i])
		if err != nil {
			return nil, err
		}
		out[i] = d
	}
	return out, nil
}

func arbitrateOne(ctx context.Context, s BudgetStore, day string, p *Pending) (Decision, error) {
	if p.Action.PersonKey == "" {
		return Decision{}, fmt.Errorf("arbitrate action %s: %w", p.Action.ActionID, errNoPersonKey)
	}
	r := Reservation{Day: day, Keys: budgetKeys(p), Action: p.Action}
	r.Action.Status = store.StatusAllowed
	full := ReasonContention
	for range ReserveAttempts {
		out, err := s.Reserve(ctx, r)
		if errors.Is(err, ErrContention) {
			continue
		}
		if err != nil {
			return Decision{}, fmt.Errorf("arbitrate action %s: %w: %w", p.Action.ActionID, errUnknownStore, err)
		}
		if out.OK || out.Exists {
			return decide(r.Action, out), nil
		}
		full = out.Full
		break
	}
	deferred := r.Action
	deferred.Status, deferred.Reason = store.StatusDeferred, full
	out, err := s.Defer(ctx, deferred)
	if err != nil {
		return Decision{}, fmt.Errorf("defer action %s: %w: %w", p.Action.ActionID, errUnknownStore, err)
	}
	return decide(deferred, out), nil
}

func decide(a store.Action, out Outcome) Decision {
	if out.Exists {
		return Decision{ActionID: a.ActionID, Status: out.Status, Exists: true}
	}
	return Decision{ActionID: a.ActionID, Status: a.Status, Full: a.Reason}
}

func DropOptedOut(actions []Pending, optedOut map[string]bool) (kept []Pending, dropped int) {
	for i := range actions {
		if optedOut[actions[i].Action.PersonKey] {
			dropped++
			continue
		}
		kept = append(kept, actions[i])
	}
	return kept, dropped
}
