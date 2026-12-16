// Package remedy picks the cheapest repair for a model that got worse: the remedy ladder.
package remedy

import (
	"fmt"

	"github.com/quannh0308/ceap/services/internal/models/health"
)

const (
	None          = -1
	RuleDecides   = 0
	Recalibrate   = 1
	Retune        = 2
	Retrain       = 3
	FixFeatures   = 4
	NewModel      = 5
	MaxCalibError = 0.05
	TopRateMove   = 1.0 / 3
	FeatureShare  = 0.5
	FamilyCapUSD  = 10.0

	Off     = "off"
	Propose = "propose"
	Auto    = "auto"

	PathBrain   = "brain"
	PathProgram = "program"
	ModelDecide = "model"
	RuleDecide  = "rule"

	ActRun     = "run"
	ActPropose = "propose"
	ActNone    = "none"
)

var Names = [...]string{"The rule decides", "Recalibrate", "Retune the threshold", "Retrain on a recent window with replay", "Fix features", "New model"}

// CapUSD is the monthly cost cap of one automatic rung per model.
var CapUSD = [...]float64{0, 0.10, 0.05, 2.00, 0, 0}

// Evidence is what the monitor, the slice job and the weekly schedule found for one model.
type Evidence struct {
	RuleBeats         bool
	Calibration       *float64
	ConceptDrift      bool
	TopRateMove       *float64
	BudgetChanged     bool
	TopFeatureDrifted bool
	TopFeature        string
	Weekly            bool
	RetrainFailed     bool
	RecalibFailed     bool
	RetuneFailed      bool
	FixFailed         bool
	TopDriftImpact    float64
}

// Input is everything Decide needs; it reads nothing itself.
type Input struct {
	Path            string
	Decider         string
	Mode            string
	Evidence        Evidence
	SpentUSD        [6]float64
	EstimateUSD     [6]float64
	FamilySpentUSD  float64
	RetrainThisWeek bool
}

// Decision is the rung CEAP picks and what it does with it.
type Decision struct {
	Rung   int
	Action string
	Reason string
	Capped bool
}

// Applies says whether a rung can run on a path, given what decides now.
func Applies(rung int, path, decider string) bool {
	if rung <= Recalibrate {
		return path == PathBrain && decider == ModelDecide
	}
	return rung <= NewModel
}

// Triggered says whether the trigger of one rung holds, with the reason in plain words.
func Triggered(rung int, e Evidence) (held bool, why string) {
	calibrated := e.Calibration == nil || *e.Calibration <= MaxCalibError
	switch rung {
	case RuleDecides:
		return e.RuleBeats, "the rule beats the champion on new labels"
	case Recalibrate:
		return !calibrated && !e.ConceptDrift, "the calibration error is above 0.05 and the AUC shows no concept drift"
	case Retune:
		moved := e.TopRateMove != nil && *e.TopRateMove > TopRateMove
		return calibrated && (moved || e.BudgetChanged), "the positive rate of the top k moved by more than a third, or the budget changed"
	case Retrain:
		return e.ConceptDrift || e.TopFeatureDrifted || e.Weekly, retrainReason(e)
	case FixFeatures:
		return e.RetrainFailed || e.TopDriftImpact > FeatureShare, "the retrain failed its gate, or one feature holds over half of the drift impact"
	case NewModel:
		return e.RetrainFailed && e.FixFailed, "the retrain and the feature fix both failed"
	}
	return false, ""
}

func retrainReason(e Evidence) string {
	switch {
	case e.ConceptDrift:
		return "concept drift on new labels"
	case e.TopFeatureDrifted && e.TopFeature != "":
		return lowerFirst(health.LabelOf(e.TopFeature)) + ", a top-3 feature by importance, drifted"
	case e.TopFeatureDrifted:
		return "a feature in the top 3 by importance drifted"
	}
	return "the weekly relearn"
}

// Decide returns the lowest rung whose trigger holds and that applies on the path, and whether it runs or waits for a person.
func Decide(in Input) Decision {
	if in.Mode == Off {
		return Decision{Rung: None, Action: ActNone, Reason: "the remedy mode is off"}
	}
	for rung := RuleDecides; rung <= NewModel; rung++ {
		if !Applies(rung, in.Path, in.Decider) {
			continue
		}
		if held, why := Triggered(rung, in.Evidence); held && !tried(rung, in.Evidence) {
			return act(in, rung, why)
		}
	}
	return Decision{Rung: None, Action: ActNone, Reason: "no trigger holds"}
}

// tried says whether a rung already failed its gate on this evidence, so the ladder moves up; the weekly schedule retries the retrain.
func tried(rung int, e Evidence) bool {
	switch rung {
	case Recalibrate:
		return e.RecalibFailed
	case Retune:
		return e.RetuneFailed
	case Retrain:
		return e.RetrainFailed && !e.Weekly
	}
	return false
}

func act(in Input, rung int, why string) Decision {
	d := Decision{Rung: rung, Action: ActPropose, Reason: why}
	switch {
	case rung == RuleDecides:
		d.Action = ActRun
	case rung >= FixFeatures:
		d.Reason = why + "; a person reviews it"
	case in.Mode != Auto:
		d.Reason = why + "; the mode is propose"
	case rung == Retrain && in.RetrainThisWeek:
		d.Capped, d.Reason = true, why+"; a retrain already ran this week"
	case in.SpentUSD[rung]+in.EstimateUSD[rung] > CapUSD[rung]:
		d.Capped, d.Reason = true, fmt.Sprintf("%s; it would pass its cap of USD %.2f this month", why, CapUSD[rung])
	case in.FamilySpentUSD+in.EstimateUSD[rung] > FamilyCapUSD:
		d.Capped, d.Reason = true, fmt.Sprintf("%s; it would pass the family cap of USD %.2f this month", why, FamilyCapUSD)
	default:
		d.Action = ActRun
	}
	return d
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	return string(s[0]|0x20) + s[1:]
}
