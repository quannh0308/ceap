package home

import (
	"fmt"
	"math"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

const (
	ActionWatchLate = "watch-late-orders"
	OutcomeLowScore = "low-score-risk"
	OutcomeWriter   = "review-writer"
	TopDrivers      = 3
	KindCheck       = "check"
	OpenDays        = 60
)

// Prediction is what one champion model says about the family's records, from the brain job's score summary.
type Prediction struct {
	Model            string
	Decider          string
	Version          int
	People           int64
	PersonChance     float64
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

// Treated is how many records an action reaches once its comparison group is kept out.
func Treated(reach int64, holdout float64) int64 {
	return reach - int64(math.Round(float64(reach)*holdout))
}

func valueAction(a *Action, p Prediction, reach int64, chance float64, unit string) {
	ev := float64(Treated(reach, a.Holdout)) * chance
	a.ExpectedValue, a.Chance, a.Model, a.OutcomeUnit, a.Decider = &ev, &chance, p.Model, unit, p.Decider
	a.Drivers = p.Drivers[:min(TopDrivers, len(p.Drivers))]
}

func watchAction(x Facts) (Action, bool) {
	p, ok := x.Predictions[OutcomeLowScore]
	if !ok || x.Family.Shop.Orders == "" {
		return Action{}, false
	}
	a := Action{ID: ActionWatchLate, Kind: KindCheck, By: BySource, Title: "Watch open orders at risk of a bad review",
		Count: p.Watch, Unit: "orders", Dataset: x.Family.Shop.Orders, Evidence: watchSQL(x.Family, p)}
	if p.Open == 0 {
		a.Blocked = "No order is open in the latest data: 0 orders without a delivery date in the last 60 days, so there is nothing to watch."
		a.Why = "The low-score model is ready, but every recent order is delivered."
		return a, true
	}
	a.Why = describeWatch(p)
	valueAction(&a, p, p.Watch, p.WatchChance, "bad reviews spotted early")
	return a, true
}

// watchSQL counts the scored orders above the cut that are open: placed in the last OpenDays days of the data and not delivered, as the brain job counts them.
func watchSQL(f Family, p Prediction) string {
	s := f.Shop
	cut := fmt.Sprintf("s.chance > %.4f", p.TopCut)
	if s.OrderKey == "" || s.OrderedAt == "" {
		return "SELECT count(*) FROM " + q(p.ScoreTable) + " s WHERE " + cut
	}
	orders, ordered := business.Pin(f.Table(s.Orders)), ts("o."+q(s.OrderedAt))
	open := "TRUE"
	if s.DeliveredAt != "" {
		open = ts("o."+q(s.DeliveredAt)) + " IS NULL"
	}
	return fmt.Sprintf("SELECT count(DISTINCT s.entity_key) FROM %s s JOIN %s o ON CAST(o.%s AS varchar) = s.entity_key WHERE %s AND %s "+
		"AND %s >= (SELECT max(%s) FROM %s) - INTERVAL '%d' DAY", q(p.ScoreTable), orders, q(s.OrderKey), cut, open, ordered, ts(q(s.OrderedAt)), orders, OpenDays)
}

func describeWatch(p Prediction) string {
	if p.Watch == p.Open {
		return fmt.Sprintf("All %s open orders are watched: placed in the last %d days of the data and not delivered yet; orders like these got a 1 or 2 star review %.1f%% of the time.", formatCount(p.Open), OpenDays, 100*p.WatchChance)
	}
	return fmt.Sprintf("%s of %s open orders, placed in the last %d days of the data and not delivered yet, have a chance above %.1f%% of a 1 or 2 star review, the top 10%% cut; %s.",
		formatCount(p.Watch), formatCount(p.Open), OpenDays, 100*p.TopCut, DecidedBy(p))
}

// DecidedBy says in plain words what set the chance: the champion model or the rule.
func DecidedBy(p Prediction) string {
	if p.Decider == "rule" {
		return "decided by the " + p.Model
	}
	return "decided by the model " + p.Model
}

// ChancePerPerson is the chance a person writes at least one review over their eligible orders, falling back to the order chance.
func ChancePerPerson(p Prediction) (chance float64, unit string) {
	if p.People > 0 {
		return p.PersonChance, "people who write a review"
	}
	return p.UnreviewedChance, "reviews"
}

func PlanRisk(p Prediction, ok bool) *RiskPlan {
	if !ok || p.ScoreTable == "" {
		return nil
	}
	return &RiskPlan{Table: p.ScoreTable, Version: p.Version, TopCut: p.TopCut}
}
