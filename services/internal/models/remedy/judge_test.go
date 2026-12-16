package remedy

import (
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/health"
)

func shadowFacts(ref string, records ...int) Facts {
	prev := 20
	r := &health.Record{DataVersion: 106}
	for i, n := range records {
		r.Shadow.Points = append(r.Shadow.Points, health.Point{DataVersion: 104 + i, ChallengerVersion: &prev, Records: n, Gap: &health.Bound{Low: 0.01, High: 0.05}})
	}
	return Facts{Ref: ref, Previous: 20, Champion: 23, Health: r, Events: []Event{{Rung: Retrain, Action: "applied", DataVersion: 103}}}
}

func TestAutoRollbackWaitsForFiveHundredShadowRecords(t *testing.T) {
	if back, why := AutoRollback(shadowFacts("low-score-risk@d", 200, 250)); back || !strings.HasPrefix(why, "Not judged yet: 450 of 500") {
		t.Fatalf("%v %s", back, why)
	}
	if back, _ := AutoRollback(shadowFacts("low-score-risk@d", 300, 300)); !back {
		t.Fatal("the previous champion won on 600 records")
	}
	f := shadowFacts("low-score-risk@d", 300, 300)
	f.Health.Shadow.Points[1].Gap = &health.Bound{Low: -0.01, High: 0.04}
	if back, why := AutoRollback(f); back || !strings.Contains(why, "the change holds") {
		t.Fatalf("%v %s", back, why)
	}
}

func TestRepurchaseHasNoAutomaticRollback(t *testing.T) {
	if back, why := AutoRollback(shadowFacts("repurchase@d", 900)); back || !strings.Contains(why, "180 days") {
		t.Fatalf("%v %s", back, why)
	}
}

func TestOnlyThreeDataVersionsCount(t *testing.T) {
	if back, _ := AutoRollback(shadowFacts("low-score-risk@d", 0, 0, 0, 900)); back {
		t.Fatal("a point four versions after the change counted")
	}
}

func TestRowsShowWhatAppliesAndWhoRunsIt(t *testing.T) {
	f := Facts{Path: PathBrain, Decider: RuleDecide, Mode: Propose}
	rows := Rows(f, Evidence{})
	if rows[RuleDecides].Applies || rows[Recalibrate].Applies || !rows[Retune].Applies || rows[Retune].Who != "a person accepts the proposal" {
		t.Fatalf("%+v", rows)
	}
	if rows[Retrain].CostUSD != RetrainUSD || rows[FixFeatures].Gate != GatePerson {
		t.Fatalf("%+v", rows[Retrain])
	}
	if !strings.Contains(rows[Retrain].Who, "with no champion yet, a version that passes the champion bar becomes the champion") {
		t.Fatalf("%+v", rows[Retrain])
	}
	f = Facts{Path: PathProgram, Decider: ModelDecide, Mode: Auto}
	if rows = Rows(f, Evidence{}); !strings.HasPrefix(rows[RuleDecides].Detail, "Not on the response model path") {
		t.Fatalf("%+v", rows[RuleDecides])
	}
}

func TestNextNamesTheProposalOrTheFix(t *testing.T) {
	f := Facts{Champion: 21, Proposal: &Proposal{State: "waiting", Version: 25, Current: 21, AUC: 0.8, CurrentAUC: 0.76}}
	if got := Next(f, Decision{Rung: None}, nil); !strings.HasPrefix(got, "Accept the retrain proposal: version 25") {
		t.Fatal(got)
	}
	g := &Gaps{Features: []Impact{{Feature: "days_late", PSI: 0.172, Impact: 0.52}, {Feature: "days_to_delivery", PSI: 0.39, Impact: 0.4}},
		Confirmed: []Slice{{Feature: "region", Value: "SP"}}}
	got := Next(Facts{Gaps: g}, Decision{Rung: FixFeatures, Action: ActPropose}, nil)
	want := "Review a feature fix for days late against the promised date: PSI 0.172, 52% of the drift impact. It is built from the delivery date and the promised date. " +
		"Days from purchase to delivery moved more (PSI 0.390); it is built from the purchase date and the delivery date. The error comes most from buyer region = SP."
	if !strings.HasPrefix(got, want) {
		t.Fatal(got)
	}
	f = Facts{Gaps: g, Events: []Event{{Rung: FixFeatures, Action: "accepted"}}}
	if got := Next(f, Decision{Rung: FixFeatures, Action: ActPropose}, nil); !strings.HasPrefix(got, "A person accepted the feature fix for days late") || !strings.Contains(got, "The data owner changes how it is built") {
		t.Fatal(got)
	}
	if got := Next(Facts{Attention: "Fix the label checks first."}, Decision{Rung: None}, nil); got != "Fix the label checks first." {
		t.Fatal(got)
	}
}

func TestRetrainThisWeek(t *testing.T) {
	now := time.Date(2026, 12, 16, 9, 0, 0, 0, time.UTC)
	events := []Event{{At: "2026-12-14T03:20:00Z", Rung: Retrain, Action: "proposed"}}
	if !RetrainThisWeek(events, now) || RetrainThisWeek(events, now.AddDate(0, 0, 7)) {
		t.Fatal("week check")
	}
	if RetrainThisWeek([]Event{{At: "2026-12-14T03:20:00Z", Rung: Retrain, Action: "capped"}}, now) {
		t.Fatal("a capped retrain did not run")
	}
}

func TestNextNamesTheDriftedTopFeatureForTheWeeklyRetrain(t *testing.T) {
	r := &health.Record{DataVersion: 108, Flags: []string{"drift:days_to_delivery"}}
	f := Facts{Path: PathBrain, Decider: ModelDecide, Mode: Propose, Health: r, Champion: 23, Drivers: map[string]float64{"days_to_delivery": 0.5, "price": 0.1}}
	d := Decide(InputOf(f, false))
	got := Next(f, d, Rows(f, EvidenceOf(f)))
	if got != "CEAP retrains it with replay at the next weekly relearn, Monday 03:00 UTC, because days from purchase to delivery, a top-3 feature by importance, drifted. If it passes its gate, it waits for you." {
		t.Fatal(got)
	}
}

func TestARollBackOrAnAcceptCarriesNoGateResult(t *testing.T) {
	events := []Event{{Rung: Retrain, Action: "failed", Text: "failed"}, {Rung: Retrain, Action: "rolled_back"}}
	if lastAction(events, Retrain) != "failed" {
		t.Fatal("a roll back hid the failed gate")
	}
	if state, _ := retrainGate(nil, events); state != GateFailed {
		t.Fatal(state)
	}
	events = append(events, Event{Rung: FixFeatures, Action: "accepted"})
	f := Facts{Events: events, Champion: 13}
	if got := Next(f, Decision{Rung: FixFeatures, Action: ActPropose}, nil); !strings.HasPrefix(got, "A person accepted the feature fix") {
		t.Fatal(got)
	}
}
