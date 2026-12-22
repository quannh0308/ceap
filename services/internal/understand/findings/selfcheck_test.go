package findings

import (
	"strings"
	"testing"
)

func run(finder, at, _ string, passed bool, value float64, rows int64) Run {
	return Run{Dataset: "d", Version: 2, Finder: finder, RunID: "r" + at, At: at, State: stateSucceeded, Rows: rows,
		Judge: &Judge{Name: "spike_recall", Value: value, Bar: 0.8, Passed: passed}}
}

func TestAFinderThatPassedOnTheSameDataAndFailsNowIsARegression(t *testing.T) {
	runs := []Run{run(Anomalies, "2026-12-22T11:50:04Z", "a", true, 1, 9), run(Anomalies, "2026-12-22T12:49:39Z", "b", false, 0.12, 9),
		run(Forecast, "2026-12-22T11:00:00Z", "a", false, 0.1, 9), run(Forecast, "2026-12-22T12:00:00Z", "b", true, 0.9, 9)}
	got := Regressions(runs)
	if len(got) != 1 || got[0].Finder != Anomalies || got[0].Passed.At != "2026-12-22T11:50:04Z" || got[0].Failed.At != "2026-12-22T12:49:39Z" {
		t.Fatalf("%+v", got)
	}
	text := RegressionText(got[0])
	if !strings.HasPrefix(text, "Unusual days passed its check") || !strings.Contains(text, "100.0%") || !strings.Contains(text, "12.0%") {
		t.Fatalf("%q", text)
	}
	if again := Regressions(append(runs, run(Anomalies, "2026-12-22T14:00:00Z", "c", true, 0.9, 9))); len(again) != 0 {
		t.Fatalf("a finder that passes again is no regression: %+v", again)
	}
}

func TestAPassedFinderWithNoSummaryLineSaysWhy(t *testing.T) {
	runs := []Run{run(Changes, "2026-12-22T10:00:00Z", "a", true, 0, 0), run(Forecast, "2026-12-22T10:00:00Z", "a", true, 0.14, 42)}
	f := Build(runs, Outputs{}, nil)
	why := map[string]string{}
	for _, u := range f.Unshown {
		why[u.Finder] = u.Reason
	}
	if !strings.Contains(why[Changes], "found nothing") || !strings.Contains(why[Forecast], "no line CEAP can say") {
		t.Fatalf("%+v", f.Unshown)
	}
}
