package arbiter

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memBudgets struct {
	mu        sync.Mutex
	used      map[string]int
	caps      map[string]int
	actions   map[string]store.Action
	conflicts int
	err       error
}

func newMemBudgets() *memBudgets {
	return &memBudgets{used: map[string]int{}, caps: map[string]int{}, actions: map[string]store.Action{}}
}

func (m *memBudgets) Reserve(_ context.Context, r Reservation) (Outcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return Outcome{}, m.err
	}
	if m.conflicts > 0 {
		m.conflicts--
		return Outcome{}, ErrContention
	}
	for _, k := range r.Keys {
		if m.used[k.PK+r.Day] >= k.Cap {
			return Outcome{Full: k.PK}, nil
		}
	}
	if a, ok := m.actions[r.Action.ActionID]; ok {
		return Outcome{Exists: true, Status: a.Status}, nil
	}
	for _, k := range r.Keys {
		m.used[k.PK+r.Day]++
		m.caps[k.PK+r.Day] = k.Cap
	}
	m.actions[r.Action.ActionID] = r.Action
	return Outcome{OK: true}, nil
}

func (m *memBudgets) Preempt(_ context.Context, day string, keys []BudgetKey, a store.Action) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.actions[a.ActionID].Status != store.StatusAllowed {
		return false, nil
	}
	for _, k := range keys {
		m.used[k.PK+day]--
	}
	a.Status, a.Reason = store.StatusDeferred, ReasonPreempted
	m.actions[a.ActionID] = a
	return true, nil
}

func (m *memBudgets) Release(_ context.Context, day string, keys []BudgetKey) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, k := range keys {
		if m.used[k.PK+day] > 0 {
			m.used[k.PK+day]--
		}
	}
	return m.err
}

func (m *memBudgets) Defer(_ context.Context, a store.Action) (Outcome, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if old, ok := m.actions[a.ActionID]; ok {
		return Outcome{Exists: true, Status: old.Status}, nil
	}
	m.actions[a.ActionID] = a
	return Outcome{OK: true}, nil
}

func buildPending(id, person, programID string, priority int, ev float64, budget map[string]float64) Pending {
	return Pending{
		Action:   store.Action{RunID: "r1", ActionID: id, ProgramID: programID, PersonKey: person, Channel: "email", Kind: "ask", EV: ev},
		Spec:     buildSpec(budget),
		Priority: priority,
	}
}

func buildSpec(budget map[string]float64) program.Spec {
	return program.Spec{Arbitration: program.Arbitration{Budget: budget}}
}

func TestBudgetKeys(t *testing.T) {
	p := buildPending("a", "p1", "review-request", 30, 0.1, map[string]float64{"asks_per_owner_per_day": 20.7})
	want := []BudgetKey{{PK: "BUDGET#shared#person:p1", Cap: 1}, {PK: "BUDGET#review-request#owner:p1", Cap: 20}}
	if diff := cmp.Diff(want, budgetKeys(&p)); diff != "" {
		t.Fatalf("keys (-want +got):\n%s", diff)
	}
	p.Action.Channel, p.Spec.Arbitration.Budget = "webhook", map[string]float64{"asks_per_person_per_day": 3}
	if keys := budgetKeys(&p); len(keys) != 0 {
		t.Fatalf("a webhook ask without an owner budget has keys %v", keys)
	}
	p.Action.Channel = "sms"
	if diff := cmp.Diff([]BudgetKey{{PK: "BUDGET#shared#person:p1", Cap: 3}}, budgetKeys(&p)); diff != "" {
		t.Fatalf("keys (-want +got):\n%s", diff)
	}
}

func TestArbitrateBatchOrdersByPriorityThenValue(t *testing.T) {
	s := newMemBudgets()
	batch := []Pending{
		buildPending("low", "p1", "a", 10, 0.9, nil),
		buildPending("high-cheap", "p1", "b", 50, 0.1, nil),
		buildPending("high-best", "p2", "b", 50, 0.5, nil),
		buildPending("high-second", "p2", "b", 50, 0.4, nil),
	}
	got, err := ArbitrateBatch(context.Background(), s, "2026-12-09", batch)
	if err != nil {
		t.Fatal(err)
	}
	want := []Decision{
		{ActionID: "high-best", Status: "allowed"},
		{ActionID: "high-second", Status: "deferred", Full: "BUDGET#shared#person:p2"},
		{ActionID: "high-cheap", Status: "allowed"},
		{ActionID: "low", Status: "deferred", Full: "BUDGET#shared#person:p1"},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("decisions (-want +got):\n%s", diff)
	}
	if s.actions["low"].Status != "deferred" || s.actions["low"].Reason != "BUDGET#shared#person:p1" {
		t.Fatalf("deferred item = %+v", s.actions["low"])
	}
	again, err := ArbitrateBatch(context.Background(), s, "2026-12-09", batch)
	if err != nil || again[1].Status != "deferred" || !again[0].Exists || s.used["BUDGET#shared#person:p2"+"2026-12-09"] != 1 {
		t.Fatalf("a rerun changed the budget: %+v, %v, used %v", again, err, s.used)
	}
}

func TestArbitrateBatchRetriesContentionThenDefers(t *testing.T) {
	s := newMemBudgets()
	s.conflicts = 2
	got, err := ArbitrateBatch(context.Background(), s, "2026-12-09", []Pending{buildPending("a", "p1", "x", 1, 1, nil)})
	if err != nil || got[0].Status != "allowed" {
		t.Fatalf("after two conflicts: %+v, %v", got, err)
	}
	s.conflicts = ReserveAttempts
	got, err = ArbitrateBatch(context.Background(), s, "2026-12-09", []Pending{buildPending("b", "p2", "x", 1, 1, nil)})
	if err != nil || got[0].Status != "deferred" || got[0].Full != ReasonContention {
		t.Fatalf("after %d conflicts: %+v, %v", ReserveAttempts, got, err)
	}
}

func TestArbitrateBatchErrors(t *testing.T) {
	s := newMemBudgets()
	if _, err := ArbitrateBatch(context.Background(), s, "d", []Pending{buildPending("a", "", "x", 1, 1, nil)}); !errors.Is(err, errNoPersonKey) {
		t.Fatalf("err = %v", err)
	}
	s.err = errors.New("boom")
	if _, err := ArbitrateBatch(context.Background(), s, "d", []Pending{buildPending("a", "p", "x", 1, 1, nil)}); !errors.Is(err, errUnknownStore) {
		t.Fatalf("err = %v", err)
	}
}

func TestDropOptedOut(t *testing.T) {
	batch := []Pending{buildPending("a", "p1", "x", 1, 1, nil), buildPending("b", "p2", "x", 1, 1, nil)}
	kept, dropped := DropOptedOut(batch, map[string]bool{"p1": true})
	if dropped != 1 || len(kept) != 1 || kept[0].Action.ActionID != "b" {
		t.Fatalf("kept %+v, dropped %d", kept, dropped)
	}
	if UTCDay(time.Date(2026, 12, 9, 23, 30, 0, 0, time.FixedZone("x", -3600))) != "2026-12-10" {
		t.Fatal("UTCDay must use UTC")
	}
}

func drawBatches(t *rapid.T) [][]Pending {
	persons := rapid.IntRange(1, 4).Draw(t, "persons")
	personCap := float64(rapid.IntRange(0, 3).Draw(t, "personCap"))
	ownerCap := float64(rapid.IntRange(0, 5).Draw(t, "ownerCap"))
	budget := map[string]float64{"asks_per_person_per_day": personCap, "asks_per_owner_per_day": ownerCap}
	workers := rapid.IntRange(1, 6).Draw(t, "workers")
	batches := make([][]Pending, workers)
	n := 0
	for w := range batches {
		for range rapid.IntRange(0, 8).Draw(t, "size") {
			person := fmt.Sprintf("p%d", rapid.IntRange(0, persons-1).Draw(t, "person"))
			prog := rapid.SampledFrom([]string{"a", "b"}).Draw(t, "program")
			batches[w] = append(batches[w], buildPending(fmt.Sprintf("x%d", n), person, prog, 1, 1, budget))
			n++
		}
	}
	return batches
}

func runConcurrently(batches [][]Pending, s BudgetStore) error {
	var wg sync.WaitGroup
	errs := make([]error, len(batches))
	for i, b := range batches {
		wg.Go(func() { _, errs[i] = ArbitrateBatch(context.Background(), s, "2026-12-09", b) })
	}
	wg.Wait()
	return errors.Join(errs...)
}

func TestBudgetsNeverExceedCaps(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := newMemBudgets()
		s.conflicts = rapid.IntRange(0, 4).Draw(t, "conflicts")
		if err := runConcurrently(drawBatches(t), s); err != nil {
			t.Fatal(err)
		}
		for key, used := range s.used {
			if used > s.caps[key] {
				t.Fatalf("counter %s used %d over cap %d", key, used, s.caps[key])
			}
		}
	})
}

func TestReserveIsAllOrNone(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		s := newMemBudgets()
		if err := runConcurrently(drawBatches(t), s); err != nil {
			t.Fatal(err)
		}
		counted := map[string]int{}
		for _, a := range s.actions {
			if a.Status != store.StatusAllowed {
				continue
			}
			p := Pending{Action: a, Spec: buildSpec(map[string]float64{"asks_per_owner_per_day": 1})}
			for _, k := range budgetKeys(&p) {
				counted[k.PK+"2026-12-09"]++
			}
		}
		for key, used := range s.used {
			if counted[key] != used {
				t.Fatalf("counter %s is %d but %d allowed actions hold it", key, used, counted[key])
			}
		}
	})
}

func TestAsksOfTwoUnitsCountOncePerPersonAndQuietHoursDefer(t *testing.T) {
	s := newMemBudgets()
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	daily := map[string]float64{"asks_per_person_per_day": 5}
	care, orders := buildPending("care", "h1", "care-ask", 50, 0.5, daily), buildPending("orders", "h1", "orders-ask", 40, 0.4, daily)
	care.Shares, orders.Shares = []BudgetKey{Person30Key("h1", 1, now)}, []BudgetKey{Person30Key("h1", 1, now)}
	quiet := buildPending("night", "h2", "care-ask", 50, 0.5, daily)
	quiet.Quiet = true
	got, err := ArbitrateBatch(context.Background(), s, "2026-12-16", []Pending{care, orders, quiet})
	if err != nil {
		t.Fatal(err)
	}
	if got[0].Status != store.StatusAllowed || got[1].Status != store.StatusDeferred || s.actions["orders"].Reason != org.ReasonPerson30d {
		t.Fatalf("decisions %+v, orders %+v", got, s.actions["orders"])
	}
	if got[2].Status != store.StatusDeferred || s.actions["night"].Reason != org.ReasonQuiet {
		t.Fatalf("quiet: %+v %+v", got[2], s.actions["night"])
	}
	k := Person30Key("h1", 1, now)
	if k.SK != Person30Key("h1", 1, now.AddDate(0, 0, 1)).SK && now.Unix()/(30*86400) == now.AddDate(0, 0, 1).Unix()/(30*86400) {
		t.Fatal("two days in one window must share the counter")
	}
}
