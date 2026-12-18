package api

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func passingGuidance() cube.Guidance {
	return cube.Guidance{Hours: "weekdays 7:00 to 18:59", Message: "Busy here now.", DataEnd: "2016-12-31",
		Pairs: []cube.GuidancePair{{Treated: "161", Held: "237"}, {Treated: "48", Held: "79"}},
		Power: cube.Power{Passed: true, MDEPct: 2, TargetPct: 5}}
}

func TestAGuidanceTestStartsTheDayAfterTheDataAndCannotReportWithoutNewData(t *testing.T) {
	p := cube.Plan{Dataset: "nyc_yellow", Version: 2, Place: "pu_location_id"}
	tt, err := newGuidanceTest(passingGuidance(), p, "", fixedNow, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if tt.Start != "2017-01-01" || tt.End != "2017-01-28" || !strings.Contains(tt.Program, "kind: guidance") || !strings.Contains(tt.Gaps, "pair_held") {
		t.Fatalf("test %+v", tt)
	}
	if g := convertGuidanceTest(tt, 2); g.State != "waiting_for_data" || g.Read.Text != cube.NoNewData {
		t.Fatalf("no new version %+v", g)
	}
	if g := convertGuidanceTest(tt, 3); g.State != "reading" {
		t.Fatalf("a new version %+v", g)
	}
}

func TestAGuidanceTestTheCheckRefusesDoesNotStart(t *testing.T) {
	p := cube.Plan{Dataset: "nyc_yellow", Version: 2, Place: "pu_location_id"}
	refused := passingGuidance()
	refused.Power.Passed, refused.Refused = false, "CEAP refuses this test: a 5.0% effect is below what 4 weeks can see (6.2%)."
	if _, err := newGuidanceTest(refused, p, "", fixedNow, ""); err == nil || !strings.Contains(err.Error(), "refuses") {
		t.Fatalf("a refused test started: %v", err)
	}
	warned := passingGuidance()
	warned.Conflict = "This may lower revenue: shifted rides may not come back."
	if _, err := newGuidanceTest(warned, p, "", fixedNow, ""); err == nil || !strings.Contains(err.Error(), "lower revenue") {
		t.Fatalf("a goal warned started with no goal metric: %v", err)
	}
	if _, err := newGuidanceTest(warned, p, "rides", fixedNow, ""); err != nil {
		t.Fatalf("a picked goal metric: %v", err)
	}
}
