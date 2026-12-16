package arbiter

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const testDay = "2026-12-01"

func buildHold(id string, holds float64) Pending {
	spec := program.Spec{Program: "fraud-check", Arbitration: program.Arbitration{Budget: map[string]float64{"holds_per_day": holds}}}
	return Pending{Action: store.Action{RunID: "online-2026-12-01", ActionID: id, ProgramID: "fraud-check", Kind: KindHold}, Spec: spec, Priority: 90}
}

func TestHoldKeyUsesTheProgramHoldBudget(t *testing.T) {
	p := buildHold("h1", 500.9)
	if diff := cmp.Diff([]BudgetKey{{PK: "BUDGET#fraud-check#holds", Cap: 500}}, budgetKeys(&p)); diff != "" {
		t.Fatal(diff)
	}
	if got := holdKey(program.Spec{Program: "x"}); got.Cap != 0 {
		t.Fatalf("no budget = %+v", got)
	}
}

func TestHoldsNeverTouchThePeopleBudget(t *testing.T) {
	m := newMemBudgets()
	got, err := ArbitrateBatch(context.Background(), m, testDay, []Pending{buildHold("h1", 2), buildHold("h2", 2), buildHold("h3", 2)})
	if err != nil {
		t.Fatal(err)
	}
	statuses := []string{got[0].Status, got[1].Status, got[2].Status}
	if diff := cmp.Diff([]string{store.StatusAllowed, store.StatusAllowed, store.StatusDeferred}, statuses); diff != "" {
		t.Fatal(diff)
	}
	for k := range m.used {
		if k != "BUDGET#fraud-check#holds"+testDay {
			t.Fatalf("holds used %s", k)
		}
	}
}

func TestAdmitAskDropsTheLowestPriorityUnsentAsk(t *testing.T) {
	budget := map[string]float64{"asks_per_person_per_day": 2}
	tests := []struct {
		name     string
		arriving Pending
		status   string
		dropped  string
	}{
		{"higher priority drops the lowest", buildPending("c", "p1", "fraud-check", 90, 0.1, budget), store.StatusAllowed, "b"},
		{"equal priority waits", buildPending("c", "p1", "review-request", 10, 0.1, budget), store.StatusDeferred, ""},
		{"other person is free", buildPending("c", "p2", "fraud-check", 90, 0.1, budget), store.StatusAllowed, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := newMemBudgets()
			sent := seedSent(t, m, budget)
			d, dropped, err := admitAsk(context.Background(), m, testDay, tt.arriving, sent)
			if err != nil || d.Status != tt.status || idOf(dropped) != tt.dropped {
				t.Fatalf("decision %+v dropped %v err %v", d, dropped, err)
			}
			if tt.dropped != "" && m.actions[tt.dropped].Status != store.StatusDeferred {
				t.Fatalf("dropped ask is %s", m.actions[tt.dropped].Status)
			}
		})
	}
}

func seedSent(t *testing.T, m *memBudgets, budget map[string]float64) []Pending {
	t.Helper()
	sent := []Pending{buildPending("a", "p1", "catalog-fill", 50, 0.1, budget), buildPending("b", "p1", "review-request", 10, 0.1, budget)}
	for i := range sent {
		if d, _, err := admitAsk(context.Background(), m, testDay, sent[i], nil); err != nil || d.Status != store.StatusAllowed {
			t.Fatalf("seed %s: %+v %v", sent[i].Action.ActionID, d, err)
		}
	}
	return sent
}

func idOf(p *Pending) string {
	if p == nil {
		return ""
	}
	return p.Action.ActionID
}

type refusingPreempt struct{ *memBudgets }

func (refusingPreempt) Preempt(context.Context, string, []BudgetKey, store.Action) (bool, error) {
	return false, nil
}

func TestAdmitAskDefersWhenTheDropLosesARace(t *testing.T) {
	m := refusingPreempt{newMemBudgets()}
	low := buildPending("a", "p1", "review-request", 10, 0.1, nil)
	if _, _, err := admitAsk(context.Background(), m, testDay, low, nil); err != nil {
		t.Fatal(err)
	}
	d, dropped, err := admitAsk(context.Background(), m, testDay, buildPending("b", "p1", "fraud-check", 90, 0.1, nil), []Pending{low})
	if err != nil || dropped != nil || d.Status != store.StatusDeferred || d.Full != ReasonContention {
		t.Fatalf("decision %+v dropped %v err %v", d, dropped, err)
	}
}

func TestAdmittedAsksStayUnderTheCapAndKeepPriorityOrder(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		limit := rapid.IntRange(1, 3).Draw(t, "cap")
		priorities := rapid.SliceOfN(rapid.IntRange(0, 100), 1, 12).Draw(t, "priorities")
		m := newMemBudgets()
		var sent []Pending
		budget := map[string]float64{"asks_per_person_per_day": float64(limit)}
		for i, prio := range priorities {
			p := buildPending(fmt.Sprintf("a%d", i), "p1", fmt.Sprintf("prog%d", i), prio, 0.1, budget)
			d, dropped, err := admitAsk(context.Background(), m, testDay, p, sent)
			if err != nil {
				t.Fatal(err)
			}
			if dropped != nil {
				markDropped(nil, sent, dropped.Action.ActionID)
			}
			if d.Status == store.StatusAllowed {
				sent = append(sent, p)
			}
		}
		checkAdmitted(t, m, priorities, limit)
	})
}

func checkAdmitted(t *rapid.T, m *memBudgets, priorities []int, limit int) {
	admitted, lowest, highestOut := 0, 101, -1
	for i, prio := range priorities {
		if m.actions[fmt.Sprintf("a%d", i)].Status == store.StatusAllowed {
			admitted++
			lowest = min(lowest, prio)
		} else {
			highestOut = max(highestOut, prio)
		}
	}
	if admitted > limit || admitted != min(limit, len(priorities)) || lowest < highestOut {
		t.Fatalf("admitted %d of cap %d, lowest admitted %d, highest left out %d", admitted, limit, lowest, highestOut)
	}
}
