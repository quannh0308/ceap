package arbiter

import (
	"context"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func recipeRoute(id, person, zone, kind string) Pending {
	return Pending{Action: store.Action{RunID: "r1", ActionID: id, ProgramID: "busy-zones", PersonKey: person, Kind: KindRoute},
		Recipe: &RecipeUnit{ID: "busy-zones", UnitKind: kind, Zone: zone}}
}

func TestRecipeRouteAndHandOffKeys(t *testing.T) {
	person := recipeRoute("a", "p1", "", "customer")
	if diff := cmp.Diff([]BudgetKey{{PK: "BUDGET#shared#person:p1", Cap: DefaultPersonCap}}, budgetKeys(&person)); diff != "" {
		t.Fatalf("person keys (-want +got):\n%s", diff)
	}
	person.Action.Kind = KindHandOff
	if keys := budgetKeys(&person); len(keys) != 1 || keys[0].PK != "BUDGET#shared#person:p1" {
		t.Fatalf("a recipe hand-off on a person has keys %v", keys)
	}
	zone := recipeRoute("b", "", "161", unitZoneHour)
	if diff := cmp.Diff([]BudgetKey{{PK: "BUDGET#zone:161", Cap: DefaultZoneCap}}, budgetKeys(&zone)); diff != "" {
		t.Fatalf("zone keys (-want +got):\n%s", diff)
	}
	plain := recipeRoute("c", "p1", "", "customer")
	plain.Recipe = nil
	if keys := budgetKeys(&plain); keys != nil {
		t.Fatalf("a route of a program that is not a recipe has keys %v", keys)
	}
}

func TestRecipeRouteSharesThePersonDayWithAnEmailProgram(t *testing.T) {
	s := newMemBudgets()
	email := buildPending("email", "p1", "welcome", 10, 0.5, nil)
	if _, err := ArbitrateBatch(context.Background(), s, "2026-12-21", []Pending{email}); err != nil {
		t.Fatal(err)
	}
	got, err := ArbitrateBatch(context.Background(), s, "2026-12-21", []Pending{recipeRoute("route", "p1", "", "customer")})
	if err != nil || got[0].Status != store.StatusDeferred || got[0].Full != "BUDGET#shared#person:p1" {
		t.Fatalf("the recipe send to a person the email reached = %+v, %v", got, err)
	}
}

func TestTheEleventhRecipeRouteOnOneZoneIsDeferred(t *testing.T) {
	s := newMemBudgets()
	var batch []Pending
	for i := range DefaultZoneCap + 1 {
		batch = append(batch, recipeRoute(fmt.Sprintf("z%02d", i), "", "161", unitZoneHour))
	}
	batch = append(batch, recipeRoute("other", "", "230", unitZoneHour))
	got, err := ArbitrateBatch(context.Background(), s, "2026-12-21", batch)
	if err != nil {
		t.Fatal(err)
	}
	deferred := 0
	for _, d := range got {
		if d.Status == store.StatusDeferred {
			deferred++
			if d.ActionID == "other" || d.Full != "BUDGET#zone:161" {
				t.Fatalf("deferred %+v", d)
			}
		}
	}
	if deferred != 1 {
		t.Fatalf("%d of %d zone actions deferred, want 1", deferred, len(got))
	}
	plain := recipeRoute("plain", "", "161", unitZoneHour)
	plain.Recipe = nil
	got, err = ArbitrateBatch(context.Background(), s, "2026-12-21", []Pending{plain})
	if err != nil || got[0].Status != store.StatusAllowed {
		t.Fatalf("a route that is not a recipe was deferred: %+v, %v", got, err)
	}
}

func TestARecipeRouteOnAPersonNeedsItsPersonKey(t *testing.T) {
	_, err := ArbitrateBatch(context.Background(), newMemBudgets(), "2026-12-21", []Pending{recipeRoute("a", "", "", "customer")})
	if err == nil {
		t.Fatal("a person recipe route with no person key passed")
	}
}
