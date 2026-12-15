package home

import (
	"fmt"
)

const (
	ActionWatchLate = "watch-late-orders"
	OutcomeLowScore = "low-score-risk"
	OutcomeWriter   = "review-writer"
	ContactCost     = 0.01
	TopDrivers      = 3
	KindCheck       = "check"
)

// Prediction is what one champion model says about the family's records, from the brain job's score summary.
type Prediction struct {
	Model            string
	Version          int
	Drivers          []PredictionDriver
	TopCut           float64
	Open, Watch      int64
	WatchChance      float64
	Unreviewed       int64
	UnreviewedChance float64
	ScoreTable       string
	ProductTable     string
}

type PredictionDriver struct {
	Feature, Label, Direction string
	Weight                    float64
}

func valueAction(a *Action, p Prediction, reach int64, chance float64, unit string) {
	ev := float64(reach)*chance - ContactCost*float64(reach)
	a.ExpectedValue, a.Chance, a.Model, a.OutcomeUnit = &ev, &chance, p.Model, unit
	a.Drivers = p.Drivers[:min(TopDrivers, len(p.Drivers))]
}

func watchAction(x Facts) (Action, bool) {
	p, ok := x.Predictions[OutcomeLowScore]
	if !ok || x.Family.Shop.Orders == "" {
		return Action{}, false
	}
	a := Action{ID: ActionWatchLate, Kind: KindCheck, By: BySource, Title: "Watch open orders at risk of a bad review",
		Count: p.Watch, Unit: "orders", Dataset: x.Family.Shop.Orders, Evidence: "SELECT count(*) FROM " + q(p.ScoreTable) + fmt.Sprintf(" WHERE chance >= %.4f", p.TopCut)}
	if p.Open == 0 {
		a.Blocked = "No order is open in the latest data: 0 orders without a delivery date in the last 60 days, so there is nothing to watch."
		a.Why = "The low-score model is ready, but every recent order is delivered."
		return a, true
	}
	a.Why = fmt.Sprintf("%s of %s open orders are in the model's top 10%% risk of a 1 or 2 star review.", formatCount(p.Watch), formatCount(p.Open))
	valueAction(&a, p, p.Watch, p.WatchChance, "bad reviews caught")
	return a, true
}

func PlanRisk(p Prediction, ok bool) *RiskPlan {
	if !ok || p.ScoreTable == "" {
		return nil
	}
	return &RiskPlan{Table: p.ScoreTable, Version: p.Version, TopCut: p.TopCut}
}
