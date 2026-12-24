package writeup

import (
	"slices"
	"strings"
	"testing"
	"time"
)

func busyForecast() Measured {
	return Measured{Recipe: "busy-zones", Measure: "rides", Unit: "zone-hour", Passed: true,
		Bands: []MeasuredBand{{Days: "1-7", WAPE: 0.183, Gain: 0.241}, {Days: "8-14", WAPE: 0.21, Gain: 0.152}}}
}

func TestTheBusyZoneActionStaysNotCheckedAndTheMeasuredForecastIsItsOwnFact(t *testing.T) {
	in, b, r, c := loadFixture(t, "nyc_yellow")
	in.Practices = append(in.Practices, Practice{ID: "traffic_guidance", Lever: "move", Data: DataNotChecked, Setter: SetterYou,
		Source: &Source{URL: "https://support.google.com/maps/answer/7565193?hl=en", Title: "support.google.com", Quote: "check typical traffic before you drive", Read: "2026-12-19"}})
	in.Measured = []Measured{busyForecast()}
	blobs := memBlobs{}
	w := &Writer{Inputs: fixedInputs{in}, Built: fixedBuilt{b}, Runs: fixedRuns{r}, Cost: fixedCost{c}, Blobs: blobs, Now: func() time.Time { return writtenAt }}
	brief := composeRead(t, w, "nyc_yellow")
	if !slices.ContainsFunc(brief.Suggests, func(s Suggestion) bool {
		return strings.Contains(s.Text, "Industry practice, not checked on your data.")
	}) {
		t.Fatalf("no suggestion keeps not checked: %+v", brief.Suggests)
	}
	i := slices.IndexFunc(brief.Learnt, func(s Item) bool { return strings.HasPrefix(s.Text, "Measured on your data") })
	if i < 0 {
		t.Fatalf("no measured fact in %+v", brief.Learnt)
	}
	for _, n := range []string{"18.3%", "24.1%"} {
		if !strings.Contains(brief.Learnt[i].Text, n) {
			t.Fatalf("%q lacks %s", brief.Learnt[i].Text, n)
		}
	}
	for _, n := range []string{"21.0%", "15.2%"} {
		if !strings.Contains(brief.Learnt[i].ReadAs, n) || strings.Contains(brief.Learnt[i].Text, n) {
			t.Fatalf("the later horizon %s is not in the fold only: %+v", n, brief.Learnt[i])
		}
	}
}

func TestAMeasuredForecastThatDidNotBeatLastWeekSaysSo(t *testing.T) {
	m := busyForecast()
	if got := MeasuredText(&m); got != "Measured on your data, the rides forecast for days 1 to 7 is off by 18.3% a zone-hour, 24.1% better than the same hour a week earlier." {
		t.Fatal(got)
	}
	if got := MeasuredMore(&m); got != "For days 8 to 14 it is off by 21.0%, 15.2% better." {
		t.Fatal(got)
	}
	m.Passed = false
	if got := MeasuredText(&m); !strings.Contains(got, "did not beat the same hour a week earlier") {
		t.Fatal(got)
	}
	if len(measuredFacts(&Inputs{Measured: []Measured{{Recipe: "x"}}})) != 0 {
		t.Fatal("a recipe with no bands makes a fact")
	}
}
