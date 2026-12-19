package program

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAGuidanceBundleIsAValidProgramWithItsPairsFixed(t *testing.T) {
	b, err := GuidanceBundle(GuidancePlan{Dataset: "nyc_yellow", Place: "pu_location_id", Hours: "weekdays 7:00 to 18:59", Message: "Busy here now: riders are waiting.",
		Treated: []string{"161", "48"}, Held: []string{"237", "79"}})
	if err != nil {
		t.Fatal(err)
	}
	parsed, problems := ParseBundle([]byte(b.SpecYAML), []byte(b.GapsSQL))
	if len(problems) > 0 {
		t.Fatalf("parse %+v", problems)
	}
	if problems, _ := ValidateRules(parsed); len(problems) > 0 {
		t.Fatalf("rules %+v\n%s\n%s", problems, b.SpecYAML, b.GapsSQL)
	}
	if a := parsed.Spec.Actions[0]; a.Kind != "guidance" || a.Arguments["zones"] != "161,48" || parsed.Spec.Holdout != 0.5 {
		t.Fatalf("spec %+v", parsed.Spec)
	}
	if !strings.Contains(b.GapsSQL, "WHEN zone IN ('161', '48') THEN 'pair_treated' ELSE 'pair_held'") || !strings.Contains(b.GapsSQL, "riders are waiting") {
		t.Fatalf("gaps %s", b.GapsSQL)
	}
	if _, err := GuidanceBundle(GuidancePlan{Treated: []string{"161"}}); err == nil {
		t.Fatal("a treated zone with no held-out zone passed")
	}
	if _, err := GuidanceBundle(GuidancePlan{Treated: []string{"1; DROP"}, Held: []string{"2"}}); err == nil {
		t.Fatal("a zone that is not an id passed")
	}
	bad := parsed
	bad.Spec.Holdout = 0.1
	if problems, _ := ValidateRules(bad); len(problems) == 0 || problems[0].Path != "holdout" {
		t.Fatalf("a guidance program with a 10%% holdout %+v", problems)
	}
}

func peakValid(t *testing.T, b Bundle) Bundle {
	t.Helper()
	parsed, problems := ParseBundle([]byte(b.SpecYAML), []byte(b.GapsSQL))
	if len(problems) > 0 {
		t.Fatalf("parse %+v", problems)
	}
	if problems, _ := ValidateRules(parsed); len(problems) > 0 {
		t.Fatalf("rules %+v\n%s\n%s", problems, b.SpecYAML, b.GapsSQL)
	}
	return parsed
}

func TestAPeakPushBundleCarriesThePlanAndWaitsForAPersonOnEveryRun(t *testing.T) {
	slots := []PushSlot{{Zone: "237", Held: "79", At: "2016-12-01T18:00:00Z", SendAt: "2016-12-01T17:15:00Z", Text: "Heavy traffic expected in zone 237 around 18:00."},
		{Zone: "237", Held: "79", At: "2016-12-01T21:00:00Z", SendAt: "2016-12-01T20:15:00Z", Text: "Heavy traffic expected in zone 237 around 21:00."},
		{Zone: "161", Held: "162", At: "2016-12-02T17:00:00Z", SendAt: "2016-12-02T16:15:00Z", Text: "Heavy traffic expected in zone 161 around 17:00."}}
	b, err := PeakPushBundle(PeakPushPlan{Dataset: "nyc_yellow", Place: "pu_location_id", PlanID: "pp-1", Slots: slots})
	if err != nil {
		t.Fatal(err)
	}
	parsed := peakValid(t, b)
	s := parsed.Spec
	if s.Program != "peak-push-nyc-yellow" || s.Schedule != ScheduleManual || s.Approve != "every_run" || s.Holdout != 0.5 || s.Actions[0].Mode != "webhook" {
		t.Fatalf("spec %+v", s)
	}
	var msg PushPlanMessage
	if err := json.Unmarshal([]byte(s.Actions[0].Arguments["plan"]), &msg); err != nil {
		t.Fatal(err)
	}
	if msg.PlanID != "pp-1" || strings.Join(msg.Zones, ",") != "237,161" || strings.Join(msg.Control, ",") != "79,162" || len(msg.Slots) != 3 {
		t.Fatalf("message %+v", msg)
	}
	if !strings.Contains(b.GapsSQL, "WHEN zone IN ('237', '161') THEN 'pair_treated'") || strings.Contains(b.GapsSQL, "'237', '237'") {
		t.Fatalf("gaps %s", b.GapsSQL)
	}
	for _, bad := range []PeakPushPlan{{Dataset: "nyc_yellow", PlanID: "pp-1"}, {Dataset: "nyc_yellow", Slots: slots},
		{Dataset: "nyc_yellow", PlanID: "pp-1", Slots: []PushSlot{{Zone: "237", Held: "237"}}}, {Dataset: "nyc_yellow", PlanID: "pp-1", Slots: []PushSlot{{Zone: "1; DROP", Held: "2"}}}} {
		if _, err := PeakPushBundle(bad); err == nil {
			t.Fatalf("passed %+v", bad)
		}
	}
}

func TestAMerchantWarningBundleHoldsOutHalfTheCardsAndReadsFraudAfter(t *testing.T) {
	p := WarningPlan{Dataset: "card_history", Card: "card", MCCColumn: "mcc", Time: "timestamp", Label: "is_fraud", MCC: "5045", PlanID: "mw-card_history-8-5045",
		Message: "We saw unusual activity at some computer and software sellers. Check your recent payments and tell us if one is not yours.", Days: 30}
	b, err := WarningBundle(p)
	if err != nil {
		t.Fatal(err)
	}
	s := peakValid(t, b).Spec
	if s.Holdout != 0.5 || s.Subject != "card" || s.Approve != "every_run" || s.Actions[0].Kind != "route" || s.Outcome.WindowDays != 30 || !strings.Contains(s.Outcome.SQL, "sum(CAST(`is_fraud` AS INT)) = 0") {
		t.Fatalf("spec %+v", s)
	}
	if !strings.Contains(b.GapsSQL, "CAST(`mcc` AS STRING) = '5045'") || !strings.Contains(b.GapsSQL, "INTERVAL 30 DAYS") || !strings.Contains(b.GapsSQL, "'merchant_warning' AS field") {
		t.Fatalf("gaps %s", b.GapsSQL)
	}
	for _, bad := range []WarningPlan{{Dataset: "card_history", Card: "card; DROP", MCCColumn: "mcc", Time: "timestamp", Label: "is_fraud", MCC: "5045", PlanID: "x", Days: 30},
		{Dataset: "card_history", Card: "card", MCCColumn: "mcc", Time: "timestamp", Label: "is_fraud", MCC: "50' OR '1", PlanID: "x", Days: 30},
		{Dataset: "card_history", Card: "card", MCCColumn: "mcc", Time: "timestamp", Label: "is_fraud", MCC: "5045", PlanID: "x"}} {
		if _, err := WarningBundle(bad); err == nil {
			t.Fatalf("passed %+v", bad)
		}
	}
}
