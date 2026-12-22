package findings

import (
	"testing"
	"time"
)

func TestSnowReadsAgainstAUsualSnowyDayAndAReadingCountChangeIsNoFinding(t *testing.T) {
	snow := Outputs{Unusual: &Unusual{HasTime: true, TimeFlags: 260, Grain: "element_day", Series: "SNOW",
		At: time.Date(2016, 1, 23, 0, 0, 0, 0, time.UTC), Value: 693, Expected: 25.1, Falls: true}}
	u, _ := anomaliesItem(snow, nil)
	if want := "260 unusual days; the largest: snowfall on 23 Jan 2016, 693 mm, where a day with snowfall usually has 25.1 mm."; u.Text != want {
		t.Fatalf("got  %q\nwant %q", u.Text, want)
	}
	readings := Outputs{Change: &Change{Measure: "readings", Grain: "week", At: time.Date(2024, 12, 30, 0, 0, 0, 0, time.UTC), Before: 19, After: 11}}
	if it, ok := changesItem(readings, nil); ok {
		t.Fatalf("a reading count change is a finding: %q", it.Text)
	}
}
