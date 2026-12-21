package home

import (
	"math"
	"strings"
	"testing"
)

func lowScorePrediction(open, watch int64) Prediction {
	drivers := []PredictionDriver{{Feature: "a", Weight: 0.5}, {Feature: "b", Weight: 0.3}, {Feature: "c", Weight: 0.1}, {Feature: "d", Weight: 0.1}}
	return Prediction{Model: "low-score-risk@2", Drivers: drivers, TopCut: 0.4, Open: open, Watch: watch, WatchChance: 0.5, ScoreTable: "score_o_low_score_risk"}
}

func TestWatchActionValuesOpenOrdersAtRisk(t *testing.T) {
	x := olistFacts()
	x.Predictions = map[string]Prediction{OutcomeLowScore: lowScorePrediction(500, 60)}
	a, ok := watchAction(x)
	if !ok || a.Count != 60 || a.By != BySource || a.Blocked != "" || len(a.Drivers) != TopDrivers {
		t.Fatalf("watch %+v", a)
	}
	if *a.Chance != 0.5 || *a.ExpectedValue != 30 || a.OutcomeUnit != "bad reviews spotted early" || a.Model != "low-score-risk@2" {
		t.Fatalf("value %+v", a)
	}
	if !strings.Contains(a.Why, "60 of 500 open orders, placed in the last 60 days of the data and not delivered yet, have a chance above 40.0%") || !strings.Contains(a.Evidence, "chance > 0.4000") {
		t.Fatalf("why %q evidence %q", a.Why, a.Evidence)
	}
}

func TestWatchActionSaysAllWhenEveryOpenOrderIsAtRisk(t *testing.T) {
	x := olistFacts()
	p := lowScorePrediction(52, 52)
	p.WatchChance = 0.5982
	x.Predictions = map[string]Prediction{OutcomeLowScore: p}
	a, _ := watchAction(x)
	want := "All 52 open orders are watched: placed in the last 60 days of the data and not delivered yet; orders like these got a 1 or 2 star review 59.8% of the time."
	if a.Why != want {
		t.Fatalf("why %q", a.Why)
	}
}

func TestWatchActionIsBlockedWithNoOpenOrder(t *testing.T) {
	x := olistFacts()
	x.Predictions = map[string]Prediction{OutcomeLowScore: lowScorePrediction(0, 0)}
	all := SuggestActions(x)
	a, ok := FindAction(all, ActionWatchLate)
	if !ok || a.State != StateBlocked || a.ExpectedValue != nil || a.Count != 0 {
		t.Fatalf("watch %+v", a)
	}
	if _, ok := watchAction(olistFacts()); ok {
		t.Fatal("no model means no watch action")
	}
}

func TestRankActionsPutsValuedActionsFirstByValue(t *testing.T) {
	small, big := 3.0, 9.0
	all := []Action{
		{ID: "reach", By: ByCustomers, State: StateSuggested, Count: 1000},
		{ID: "small", By: ByCustomers, State: StateSuggested, Count: 10, ExpectedValue: &small},
		{ID: "big", By: BySource, State: StateSuggested, Count: 5, ExpectedValue: &big},
		{ID: "few", By: BySource, State: StateSuggested, Count: 2},
	}
	got := rankActions(all)
	var ids []string
	for _, a := range got {
		ids = append(ids, a.ID)
	}
	want := []string{"big", "small", "reach", "few"}
	for i := range want {
		if ids[i] != want[i] {
			t.Fatalf("order %v", ids)
		}
	}
}

func TestReviewCampaignUsesTheWriterChance(t *testing.T) {
	x := olistFacts()
	x.Predictions = map[string]Prediction{OutcomeWriter: {Model: "review-writer@1", UnreviewedChance: 0.4}}
	a, ok := reviewCampaign(x)
	treated := a.Count - int64(math.Round(float64(a.Count)*MinHoldout))
	if !ok || a.Chance == nil || *a.Chance != 0.4 || *a.ExpectedValue != float64(treated)*0.4 || a.OutcomeUnit != "reviews" {
		t.Fatalf("campaign %+v", a)
	}
}

func TestExpectedValueCountsOnlyTreatedPeople(t *testing.T) {
	a := campaign(ActionReviews, "Review campaign for products with none", "review", "daily")
	valueAction(&a, Prediction{Model: "m"}, 135, 0.4412, "people who write a review")
	if got := *a.ExpectedValue; math.Abs(got-121*0.4412) > 1e-9 {
		t.Fatalf("expected %v", got)
	}
}

func TestPlanRiskNeedsAScoreTable(t *testing.T) {
	p := lowScorePrediction(1, 1)
	p.Version = 4
	if r := PlanRisk(p, true); r == nil || r.Table != p.ScoreTable || r.Version != 4 || r.TopCut != 0.4 {
		t.Fatalf("risk %+v", r)
	}
	if PlanRisk(p, false) != nil || PlanRisk(Prediction{}, true) != nil {
		t.Fatal("no risk without a scored champion")
	}
}

func TestReviewCampaignCountsPeopleWithThePersonChance(t *testing.T) {
	x := olistFacts()
	x.Predictions = map[string]Prediction{OutcomeWriter: {Model: "rule: earlier reviews", Decider: "rule", UnreviewedChance: 0.4, People: 10, PersonChance: 0.6}}
	a, ok := reviewCampaign(x)
	if !ok || *a.Chance != 0.6 || a.OutcomeUnit != "people who write a review" || a.Decider != "rule" {
		t.Fatalf("campaign %+v", a)
	}
}

func TestWatchActionSaysTheRuleDecides(t *testing.T) {
	x := olistFacts()
	p := lowScorePrediction(52, 20)
	p.Decider, p.Model, p.Drivers = "rule", "rule: delivery days", nil
	x.Predictions = map[string]Prediction{OutcomeLowScore: p}
	a, _ := watchAction(x)
	if a.Decider != "rule" || a.ExpectedValue == nil || !strings.Contains(a.Why, "decided by the rule: delivery days") {
		t.Fatalf("watch %+v", a)
	}
	if got := DecidedBy(lowScorePrediction(1, 1)); got != "decided by the model low-score-risk@2" {
		t.Fatal(got)
	}
}
