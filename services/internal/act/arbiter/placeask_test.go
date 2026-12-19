package arbiter

import (
	"context"
	"errors"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestAnAskByPlaceAndHourAndAPriceTestNeedNoPersonKey(t *testing.T) {
	place := buildPending("zone-161", "", "ask-place-nyc-yellow", 50, 0.2, map[string]float64{"asks_per_person_per_day": 1})
	place.Action.Channel, place.Quiet = "push", true
	place.Spec.Actions = []program.Action{{Kind: "ask", Mode: program.AskModePlaceHour}}
	price := buildPending("zone-237", "", "price-test-nyc-yellow", 50, 0.2, nil)
	price.Action.Kind = program.KindPriceTest
	if keys := budgetKeys(&place); len(keys) != 0 {
		t.Fatalf("an ask by place has person keys %v", keys)
	}
	got, err := ArbitrateBatch(context.Background(), newMemBudgets(), "2026-12-19", []Pending{place, price})
	if err != nil || got[0].Status != store.StatusAllowed || got[1].Status != store.StatusAllowed {
		t.Fatalf("decisions %+v, %v", got, err)
	}
	personal := place
	personal.Spec.Actions = []program.Action{{Kind: "ask", Channel: "email"}}
	if _, err := ArbitrateBatch(context.Background(), newMemBudgets(), "2026-12-19", []Pending{personal}); !errors.Is(err, errNoPersonKey) {
		t.Fatalf("a personal ask with no person key: %v", err)
	}
}
