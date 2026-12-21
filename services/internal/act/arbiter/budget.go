package arbiter

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sort"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	DayLayout          = "2006-01-02"
	BudgetTTL          = 8 * 24 * time.Hour
	DefaultPersonCap   = 1
	ReasonContention   = "contention"
	ReasonPreempted    = "preempted"
	KindHold           = "hold"
	keyHoldsPerDay     = "holds_per_day"
	ReserveAttempts    = 3
	keyPersonPerDay    = "asks_per_person_per_day"
	keyOwnerPerDay     = "asks_per_owner_per_day"
	sharedBudgetPrefix = "BUDGET#shared#person:"
	KindFix            = "fix"
	KindRoute          = "route"
	KindGuidance       = "guidance"
	KindHandOff        = "hand_off"
	keyRerunsRunning   = "job_reruns_concurrent"
	keyRerunsPerDay    = "job_reruns_per_day"
	DefaultRerunsCap   = 2
	DefaultRerunsDay   = 10
	RerunsRunningPK    = "BUDGET#shared#" + keyRerunsRunning
	RerunsPerDayPK     = "BUDGET#shared#" + keyRerunsPerDay
	ReasonRerunsFull   = "rerun_budget_full"
	ReasonChannelShare = "channel_share"
	DefaultZoneCap     = 10
	zoneBudgetPrefix   = "BUDGET#zone:"
	unitZoneHour       = "zone_hour"
)

var (
	ErrContention   = errors.New("budget_contention")
	personChannels  = map[string]bool{"email": true, "sms": true, "push": true}
	errNoPersonKey  = errors.New("an ask has no person key")
	errUnknownStore = errors.New("budget store failed")
)

// BudgetKey is one counter an ask must fit under; a key with no SK counts per day.
type BudgetKey struct {
	PK  string
	Cap int
	SK  string
	TTL int64
}

func (k BudgetKey) sortKey(day string) string {
	if k.SK != "" {
		return k.SK
	}
	return "DAY#" + day
}

const (
	person30Prefix = "BUDGET#shared#person30:"
	windowDays     = 30
)

// Person30Key counts the asks of every unit to one person over a 30-day window, keyed by the person's hash.
// shortcut: fixed 30-day windows from the epoch, not a rolling window; switch to per-day counters summed over 30 days if a window edge matters.
func Person30Key(person string, limit int, now time.Time) BudgetKey {
	window := now.UTC().Unix() / (windowDays * 86400)
	end := (window + 1) * windowDays * 86400
	return BudgetKey{PK: person30Prefix + person, Cap: limit, SK: fmt.Sprintf("WINDOW#%d", window), TTL: end + 86400}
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
	Preempt(ctx context.Context, day string, keys []BudgetKey, a store.Action) (bool, error)
	Release(ctx context.Context, day string, keys []BudgetKey) error
}

type Pending struct {
	Action   store.Action
	Spec     program.Spec
	Priority int
	Shares   []BudgetKey
	Quiet    bool
	Recipe   *RecipeUnit
}

// RecipeUnit marks an action a model recipe sends, with the kind of unit it reaches and, for a zone-hour, its zone.
type RecipeUnit struct {
	ID       string
	UnitKind string
	Zone     string
}

// ZoneKey counts the recipe actions on one zone a day.
func ZoneKey(zone string) BudgetKey {
	return BudgetKey{PK: zoneBudgetPrefix + zone, Cap: DefaultZoneCap}
}

type Decision struct {
	ActionID, Status, Full string
	Exists                 bool
}

// IsPersonChannel says whether a channel reaches a person, so person budgets and contact rules hold.
func IsPersonChannel(channel string) bool { return personChannels[channel] }

func UTCDay(t time.Time) string { return t.UTC().Format(DayLayout) }

func readCap(spec program.Spec, key string, fallback int) (int, bool) {
	v, ok := spec.Arbitration.Budget[key]
	if !ok {
		return fallback, fallback > 0
	}
	return int(math.Floor(v)), true
}

func holdKey(spec program.Spec) BudgetKey {
	limit, _ := readCap(spec, keyHoldsPerDay, 0)
	return BudgetKey{PK: fmt.Sprintf("BUDGET#%s#holds", spec.Program), Cap: limit}
}

func RerunKeys(spec program.Spec) []BudgetKey {
	running, _ := readCap(spec, keyRerunsRunning, DefaultRerunsCap)
	perDay, _ := readCap(spec, keyRerunsPerDay, DefaultRerunsDay)
	return []BudgetKey{{PK: RerunsRunningPK, Cap: min(running, DefaultRerunsCap)}, {PK: RerunsPerDayPK, Cap: min(perDay, DefaultRerunsDay)}}
}

func RunningRerunKey() BudgetKey { return BudgetKey{PK: RerunsRunningPK, Cap: DefaultRerunsCap} }

func budgetKeys(p *Pending) []BudgetKey {
	switch p.Action.Kind {
	case KindHold:
		return []BudgetKey{holdKey(p.Spec)}
	case KindFix:
		return RerunKeys(p.Spec)
	case KindRoute, KindHandOff:
		return recipeKeys(p)
	case KindGuidance, program.KindPriceTest:
		return nil
	}
	if placeAsk(p) {
		return nil
	}
	keys := append([]BudgetKey{}, p.Shares...)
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

// recipeKeys are the keys of a recipe route or hand-off: the shared person key on a person unit, the zone key on a
// zone-hour. A route or hand-off of a program that is not a recipe has none until it is migrated.
func recipeKeys(p *Pending) []BudgetKey {
	switch {
	case p.Recipe == nil:
		return nil
	case p.Recipe.UnitKind == unitZoneHour:
		return []BudgetKey{ZoneKey(p.Recipe.Zone)}
	}
	limit, _ := readCap(p.Spec, keyPersonPerDay, DefaultPersonCap)
	return []BudgetKey{{PK: sharedBudgetPrefix + p.Action.PersonKey, Cap: limit}}
}

// ReleaseFailed gives back the day budget a recipe route or hand-off reserved when its delivery failed for good, so
// the person or zone can be reached again that day.
func ReleaseFailed(ctx context.Context, s BudgetStore, day string, p Pending) error {
	keys := recipeKeys(&p)
	if len(keys) == 0 {
		return nil
	}
	return s.Release(ctx, day, keys)
}

func orderAsks(asks []Pending) []Pending {
	sorted := make([]Pending, len(asks))
	copy(sorted, asks)
	sort.SliceStable(sorted, func(i, j int) bool {
		if sorted[i].Priority != sorted[j].Priority {
			return sorted[i].Priority > sorted[j].Priority
		}
		return sorted[i].Action.EV > sorted[j].Action.EV
	})
	return sorted
}

func ArbitrateBatch(ctx context.Context, s BudgetStore, day string, actions []Pending) ([]Decision, error) {
	sorted := orderAsks(actions)
	out := make([]Decision, 0, len(sorted))
	var sent []Pending
	for i := range sorted {
		d, dropped, err := admitAsk(ctx, s, day, sorted[i], sent)
		if err != nil {
			return nil, err
		}
		if dropped != nil {
			markDropped(out, sent, dropped.Action.ActionID)
		}
		if d.Status == store.StatusAllowed && !d.Exists {
			sent = append(sent, sorted[i])
		}
		out = append(out, d)
	}
	return out, nil
}

func markDropped(out []Decision, sent []Pending, actionID string) {
	for i := range out {
		if out[i].ActionID == actionID {
			out[i].Status, out[i].Full = store.StatusDeferred, ReasonPreempted
		}
	}
	for i := range sent {
		if sent[i].Action.ActionID == actionID {
			sent[i].Action.Status = store.StatusDeferred
		}
	}
}

// noPersonKind is whether an action reaches no single person: a hold, a fix, a route, a hand-off, guidance, a price
// test, or an ask by place and hour.
func noPersonKind(p *Pending) bool {
	switch p.Action.Kind {
	case KindHold, KindFix, KindRoute, KindHandOff, KindGuidance, program.KindPriceTest:
		return true
	}
	return placeAsk(p)
}

// placeAsk is whether a pending ask belongs to a program whose ask is by place and hour.
func placeAsk(p *Pending) bool { return p.Action.Kind == "ask" && program.HasPlaceAsk(p.Spec) }

func admitAsk(ctx context.Context, s BudgetStore, day string, a Pending, sent []Pending) (Decision, *Pending, error) {
	if a.Action.PersonKey == "" && (!noPersonKind(&a) || a.Recipe != nil && a.Recipe.UnitKind != unitZoneHour) {
		return Decision{}, nil, fmt.Errorf("arbitrate action %s: %w", a.Action.ActionID, errNoPersonKey)
	}
	if a.Quiet && personChannels[a.Action.Channel] && !placeAsk(&a) {
		d, err := deferAction(ctx, s, a.Action, org.ReasonQuiet)
		return d, nil, err
	}
	r := Reservation{Day: day, Keys: budgetKeys(&a), Action: a.Action}
	r.Action.Status = store.StatusAllowed
	out, err := reserveWithRetry(ctx, s, r)
	if err != nil {
		return Decision{}, nil, err
	}
	var dropped *Pending
	if victim := pickVictim(a, sent, out.Full); victim != nil {
		dropped, out, err = preemptAndRetry(ctx, s, r, victim)
		if err != nil {
			return Decision{}, nil, err
		}
	}
	if out.OK || out.Exists {
		return decide(r.Action, out), dropped, nil
	}
	d, err := deferAction(ctx, s, r.Action, out.Full)
	return d, dropped, err
}

func preemptAndRetry(ctx context.Context, s BudgetStore, r Reservation, victim *Pending) (*Pending, Outcome, error) {
	moved, err := s.Preempt(ctx, r.Day, budgetKeys(victim), victim.Action)
	if err != nil {
		return nil, Outcome{}, fmt.Errorf("drop action %s: %w: %w", victim.Action.ActionID, errUnknownStore, err)
	}
	if !moved {
		return nil, Outcome{Full: ReasonContention}, nil
	}
	out, err := reserveWithRetry(ctx, s, r)
	return victim, out, err
}

func pickVictim(a Pending, sent []Pending, full string) *Pending {
	if full != sharedBudgetPrefix+a.Action.PersonKey {
		return nil
	}
	var victim *Pending
	for i := range sent {
		c := &sent[i]
		if c.Action.PersonKey != a.Action.PersonKey || c.Action.Status == store.StatusDeferred || c.Priority >= a.Priority {
			continue
		}
		if victim == nil || c.Priority < victim.Priority {
			victim = c
		}
	}
	return victim
}

func reserveWithRetry(ctx context.Context, s BudgetStore, r Reservation) (Outcome, error) {
	for range ReserveAttempts {
		out, err := s.Reserve(ctx, r)
		if errors.Is(err, ErrContention) {
			continue
		}
		if err != nil {
			return Outcome{}, fmt.Errorf("arbitrate action %s: %w: %w", r.Action.ActionID, errUnknownStore, err)
		}
		return out, nil
	}
	return Outcome{Full: ReasonContention}, nil
}

func deferAction(ctx context.Context, s BudgetStore, a store.Action, full string) (Decision, error) {
	deferred := a
	deferred.Status, deferred.Reason = store.StatusDeferred, full
	if full == RerunsRunningPK || full == RerunsPerDayPK {
		slog.InfoContext(ctx, ReasonRerunsFull, "actionId", a.ActionID, "subject", a.Subject, "budget", full)
		deferred.Reason = ReasonRerunsFull
	}
	if IsChannelShare(full) {
		deferred.Reason = ReasonChannelShare
	}
	if strings.HasPrefix(full, person30Prefix) {
		deferred.Reason = org.ReasonPerson30d
	}
	out, err := s.Defer(ctx, deferred)
	if err != nil {
		return Decision{}, fmt.Errorf("defer action %s: %w: %w", a.ActionID, errUnknownStore, err)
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
