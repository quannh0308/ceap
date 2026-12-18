package program

import (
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
