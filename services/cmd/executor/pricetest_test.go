package main

import (
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func priceTestSpec(t *testing.T, mode string) string {
	t.Helper()
	p := program.PriceTestPlan{Dataset: "nyc_yellow", Place: "pu_location_id", PlanID: "set_price", Mode: mode, Practice: "peak_pricing",
		PracticeLever: program.LeverSetPrice, Setter: "NYC Taxi and Limousine Commission", Change: "a peak-hour fee", Treated: []string{"161"},
		Held: []string{"162"}, Hours: []int{17}, Power: program.PowerCheck{Passed: true, Text: "passed"}, AcceptedBy: "owner",
		Evidence: []program.Evidence{{ID: "e", Text: "No change in rides larger than 10.2%", Strength: "estimated_from_change"}}, FeePolicy: mode == program.PriceTestRoute}
	b, err := program.PriceTestBundle(p)
	if err != nil {
		t.Fatal(err)
	}
	return b.SpecYAML
}

func placeAskSpec(t *testing.T) string {
	t.Helper()
	b, err := program.PlaceAskBundle(program.PlaceAskPlan{Dataset: "nyc_yellow", Place: "pu_location_id", PlanID: "ap", Message: "How was your ride?",
		Treated: []string{"161"}, Held: []string{"162"}, Hours: []int{17}, ExpectedRides: 100})
	if err != nil {
		t.Fatal(err)
	}
	return b.SpecYAML
}

func TestAPriceTestLetterRunOnlyRendersTheLetter(t *testing.T) {
	deps, actions := stubRouteDeps(t, store.ExecutorConfig{}, nil)
	deps.programs = fakePrograms{spec: priceTestSpec(t, program.PriceTestLetter)}
	got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: program.KindPriceTest})
	if err != nil {
		t.Fatal(err)
	}
	sum := got.(LetterSummary)
	if sum.Sent || sum.Mode != program.PriceTestLetter || !strings.HasPrefix(sum.Letter, "To: NYC Taxi and Limousine Commission") || actions.listed != 0 {
		t.Fatalf("summary %+v listed %d", sum, actions.listed)
	}
	deps.programs = fakePrograms{spec: catalogSpec(t)}
	if got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: program.KindPriceTest}); err != nil || got.(LetterSummary).Letter != "" {
		t.Fatalf("a program with no price test: %+v %v", got, err)
	}
}

func TestARouteTestAndAnAskByPlaceRunOnTheRouteExecutor(t *testing.T) {
	cfg := store.ExecutorConfig{Route: &store.RouteConfig{Mode: route.ModeMCP, SecretArn: "s", Enabled: true}}
	for kind, spec := range map[string]string{program.KindPriceTest: priceTestSpec(t, program.PriceTestRoute), "ask": placeAskSpec(t)} {
		deps, actions := stubRouteDeps(t, cfg, nil)
		deps.programs = fakePrograms{spec: spec}
		got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: kind})
		if err != nil || got.(route.Summary).Kind != kind || actions.listed != 1 {
			t.Fatalf("%s: %+v listed %d err %v", kind, got, actions.listed, err)
		}
	}
	deps, _ := stubRouteDeps(t, cfg, nil)
	deps.programs = fakePrograms{spec: placeAskSpec(t)}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: "DRY", Kind: "ask"}); err == nil {
		t.Fatal("a dry run of an ask by place must not route")
	}
}

type memActions struct {
	all   []store.Action
	moved []store.Action
}

func (m *memActions) ListRunActions(context.Context, string) ([]store.Action, error) {
	return m.all, nil
}

func (m *memActions) MoveAction(_ context.Context, a *store.Action, _ string) (bool, error) {
	m.moved = append(m.moved, *a)
	return true, nil
}

func TestKindAsRouteListsOnlyItsKindAndStoresItBack(t *testing.T) {
	m := &memActions{all: []store.Action{{ActionID: "a", Kind: "ask"}, {ActionID: "r", Kind: route.Kind}, {ActionID: "b", Kind: "ask"}}}
	k := kindAsRoute{ActionStore: m, kind: "ask"}
	got, err := k.ListRunActions(context.Background(), "run")
	if err != nil || len(got) != 2 || got[0].Kind != route.Kind || got[1].ActionID != "b" || m.all[0].Kind != "ask" {
		t.Fatalf("listed %+v %v", got, err)
	}
	if _, err := k.MoveAction(context.Background(), &got[0], store.StatusAllowed); err != nil || m.moved[0].Kind != "ask" || got[0].Kind != route.Kind {
		t.Fatalf("moved %+v %v", m.moved, err)
	}
}
