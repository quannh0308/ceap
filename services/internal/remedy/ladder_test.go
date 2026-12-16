package remedy

import "testing"

func ptr(v float64) *float64 { return &v }

func TestDecide(t *testing.T) {
	cases := []struct {
		name   string
		in     Input
		rung   int
		action string
		capped bool
	}{
		{"rule beats the champion, propose", Input{Path: PathBrain, Decider: ModelDecide, Mode: Propose, Evidence: Evidence{RuleBeats: true, ConceptDrift: true}}, RuleDecides, ActRun, false},
		{"rule beats, auto", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{RuleBeats: true}}, RuleDecides, ActRun, false},
		{"off runs nothing", Input{Path: PathBrain, Decider: ModelDecide, Mode: Off, Evidence: Evidence{RuleBeats: true}}, None, ActNone, false},
		{"rule already decides: no rung 0", Input{Path: PathBrain, Decider: RuleDecide, Mode: Auto, Evidence: Evidence{RuleBeats: true}}, None, ActNone, false},
		{"recalibrate in auto", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{Calibration: ptr(0.09)}}, Recalibrate, ActRun, false},
		{"recalibrate in propose", Input{Path: PathBrain, Decider: ModelDecide, Mode: Propose, Evidence: Evidence{Calibration: ptr(0.09)}}, Recalibrate, ActPropose, false},
		{"no recalibrate under concept drift", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{Calibration: ptr(0.09), ConceptDrift: true}}, Retrain, ActRun, false},
		{"no recalibrate when the rule decides", Input{Path: PathBrain, Decider: RuleDecide, Mode: Auto, Evidence: Evidence{Calibration: ptr(0.09)}}, None, ActNone, false},
		{"no recalibrate on the response model path", Input{Path: PathProgram, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{Calibration: ptr(0.09)}}, None, ActNone, false},
		{"retune on a top rate move", Input{Path: PathProgram, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{TopRateMove: ptr(0.4)}}, Retune, ActRun, false},
		{"retune on a budget change, rule decides", Input{Path: PathBrain, Decider: RuleDecide, Mode: Auto, Evidence: Evidence{BudgetChanged: true}}, Retune, ActRun, false},
		{"no retune under a third", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{TopRateMove: ptr(0.3)}}, None, ActNone, false},
		{"retune waits when its cap is spent", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{TopRateMove: ptr(0.5)}, SpentUSD: [6]float64{2: 0.05}, EstimateUSD: [6]float64{2: 0.01}}, Retune, ActPropose, true},
		{"weekly relearn is rung 3", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{Weekly: true}}, Retrain, ActRun, false},
		{"weekly relearn in propose", Input{Path: PathBrain, Decider: ModelDecide, Mode: Propose, Evidence: Evidence{Weekly: true}}, Retrain, ActPropose, false},
		{"one retrain a week", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{TopFeatureDrifted: true}, RetrainThisWeek: true}, Retrain, ActPropose, true},
		{"retrain cap", Input{Path: PathProgram, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{ConceptDrift: true}, SpentUSD: [6]float64{3: 1.5}, EstimateUSD: [6]float64{3: 0.6}}, Retrain, ActPropose, true},
		{"family cap", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{ConceptDrift: true}, FamilySpentUSD: 9.9, EstimateUSD: [6]float64{3: 0.2}}, Retrain, ActPropose, true},
		{"retrain failed: fix features", Input{Path: PathBrain, Decider: RuleDecide, Mode: Auto, Evidence: Evidence{RetrainFailed: true}}, FixFeatures, ActPropose, false},
		{"one feature holds the drift", Input{Path: PathProgram, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{TopDriftImpact: 0.7}}, FixFeatures, ActPropose, false},
		{"new model needs both failures", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{RetrainFailed: true, FixFailed: true}}, FixFeatures, ActPropose, false},
		{"nothing holds", Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{Calibration: ptr(0.02)}}, None, ActNone, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			d := Decide(c.in)
			if d.Rung != c.rung || d.Action != c.action || d.Capped != c.capped {
				t.Fatalf("got rung %d %s capped=%v (%s), want rung %d %s capped=%v", d.Rung, d.Action, d.Capped, d.Reason, c.rung, c.action, c.capped)
			}
		})
	}
}

func TestNewModelTriggers(t *testing.T) {
	if held, _ := Triggered(NewModel, Evidence{RetrainFailed: true, FixFailed: true}); !held {
		t.Fatal("rung 5 holds when rungs 3 and 4 failed")
	}
	if held, _ := Triggered(NewModel, Evidence{RetrainFailed: true}); held {
		t.Fatal("rung 5 needs the feature fix to fail too")
	}
}

func TestApplies(t *testing.T) {
	want := map[[2]string][6]bool{
		{PathBrain, ModelDecide}:   {true, true, true, true, true, true},
		{PathBrain, RuleDecide}:    {false, false, true, true, true, true},
		{PathProgram, ModelDecide}: {false, false, true, true, true, true},
	}
	for k, rungs := range want {
		for r, ok := range rungs {
			if Applies(r, k[0], k[1]) != ok {
				t.Fatalf("rung %d on %v: want %v", r, k, ok)
			}
		}
	}
}

func TestAFailedGateMovesUpTheLadder(t *testing.T) {
	cases := []struct {
		in     Input
		rung   int
		action string
	}{
		{Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{TopFeatureDrifted: true, RetrainFailed: true}}, FixFeatures, ActPropose},
		{Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{Weekly: true, RetrainFailed: true}}, Retrain, ActRun},
		{Input{Path: PathBrain, Decider: ModelDecide, Mode: Auto, Evidence: Evidence{Calibration: ptr(0.09), RecalibFailed: true}}, None, ActNone},
	}
	for _, c := range cases {
		if d := Decide(c.in); d.Rung != c.rung || d.Action != c.action {
			t.Fatalf("got rung %d %s (%s), want %d %s", d.Rung, d.Action, d.Reason, c.rung, c.action)
		}
	}
}
