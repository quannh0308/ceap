package findings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var pageZones = cube.ZoneNames{"138": {Name: "LaGuardia Airport", Borough: "Queens"}, "162": {Name: "Midtown East", Borough: "Manhattan"}, "12": {Name: "Battery Park", Borough: "Manhattan"}}

func passedRun(finder string) Run {
	return Run{Finder: finder, RunID: "r1", State: stateSucceeded, Judge: &Judge{Name: "j", Value: 1, Bar: 0.8, Passed: true}}
}

func TestTheForecastPageNamesTheZoneAndItsRange(t *testing.T) {
	rows := []readout.Row{{"rides", "162", "hour", "2017-01-03 18:00:00.000 UTC", "797.2", "662", "892", "750"}}
	p := BuildPage(Forecast, passedRun(Forecast), rows, pageZones, "", "")
	want := "Midtown East (Manhattan), Tue 3 Jan 2017 18:00: 797 rides expected (80% range 662 to 892); the same time last week had 750."
	if len(p.Found) != 1 || p.Found[0] != want {
		t.Fatalf("found %q", p.Found)
	}
}

func TestTheAnomalyPageShowsZonesByNameAndOtherEntitiesOnlyAsCounts(t *testing.T) {
	rows := []readout.Row{
		{"time_summary", "place_hour_day", "", "place", "", "", "", "104771", "1296", "", ""},
		{"entity_summary", "", "", "card", "", "", "", "7", "6139", "0.5714", "0.6509"},
		{"entity", "", "", "zone", "12", "", "", "", "", "", ""},
		{"entity", "", "", "card", "4242424242424242", "", "", "", "", "", ""},
		{"time", "138 at 2", "2013-07-29 02:00:00.000000 UTC", "place", "", "772", "2.9", "", "", "", ""},
	}
	p := BuildPage(Anomalies, passedRun(Anomalies), rows, pageZones, "is fraud", "")
	text := strings.Join(p.Found, "\n")
	for _, want := range []string{"104,771 unusual hours across 1,296 zone and hour series it watched.", "7 of 6,139 cards look unusual.", "Of the unusual cards, 57.1% have fraud rows, against 65.1% of all cards.",
		"Unusual zone: Battery Park (Manhattan).", "LaGuardia Airport (Queens), Mon 29 Jul 2013 02:00: 772 against 2.9 expected."} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in\n%s", want, text)
		}
	}
	if strings.Contains(text, "4242") || p.Labels == nil || p.Labels.Flagged != 0.5714 {
		t.Fatalf("a card key or no label share: %s %+v", text, p.Labels)
	}
}

func TestTheChangesPageSaysTheLargestChangesAndTheirPart(t *testing.T) {
	rows := []readout.Row{
		{"change", "rides", "week", "2015-06-29", "430537", "378170", "", "", "", "2014-06-30", "2016-06-27"},
		{"change", "rides", "month", "2015-07-01", "430247", "377985", "", "", ""},
		{"count_part", "rides", "week", "2015-06-29", "", "", "place", "162", "-10473"},
	}
	p := BuildPage(Changes, passedRun(Changes), rows, pageZones, "", "")
	if len(p.Found) != 3 || p.Found[0] != "Rides fell 12.2% from the week of 29 Jun 2015: on average 430,537 a day before it, since the week of 30 Jun 2014, and 378,170 a day after it, until the week of 27 Jun 2016." ||
		p.Found[1] != "Rides fell 12.1% from Jul 2015: on average 430,247 a day before it, since the start of the data, and 377,985 a day after it, until the end of the data." ||
		p.Found[2] != "Midtown East (Manhattan) holds 20.0% of the largest change." {
		t.Fatalf("found %q", p.Found)
	}
}

func TestTheChangesPageLeavesOutAFlatChangeAndAPartWithNoValue(t *testing.T) {
	rows := []readout.Row{
		{"change", "rides", "month", "2015-07-01", "430247", "377985", "", "", ""},
		{"change", "amount", "month", "1997-12-01", "5929.52", "5928.29", "", "", ""},
		{"count_part", "rides", "month", "2015-07-01", "", "", "place", "", "-30000"},
		{"count_part", "rides", "month", "2015-07-01", "", "", "place", "162", "-10473"},
	}
	p := BuildPage(Changes, passedRun(Changes), rows, pageZones, "", "")
	if len(p.Found) != 2 || strings.Contains(strings.Join(p.Found, " "), "fell 0.0%") || strings.HasPrefix(p.Found[1], " holds") {
		t.Fatalf("found %q", p.Found)
	}
}

func TestTheIdeasPageCountsEveryVerdictAndShowsHeldTextOnlyWhenItsJudgePassed(t *testing.T) {
	rows := []readout.Row{{"held", "Weekday rides rose 4%.", "true"}, {"did_not_hold", "", "false"}, {"cannot_check", "", "false"}, {"cannot_check", "", "false"}}
	failed := passedRun(Ideas)
	failed.Judge.Passed = false
	p := BuildPage(Ideas, failed, rows, nil, "", "")
	if len(p.Found) != 2 || p.Found[0] != "2 ideas tested: 1 held and 1 did not hold. 1 held idea is new." || !strings.HasPrefix(p.Found[1], "2 more ideas could not be checked") {
		t.Fatalf("failed judge %q", p.Found)
	}
	if p := BuildPage(Ideas, passedRun(Ideas), rows, nil, "", ""); len(p.Found) != 3 || p.Found[2] != "Weekday rides rose 4%." {
		t.Fatalf("passed judge %q", p.Found)
	}
	body, _ := json.Marshal(Run{Finder: "hypotheses", RunID: "r1", State: stateSucceeded})
	runs, err := ReadRuns(context.Background(), runList{body}, "fx", 3)
	if err != nil || len(RunsOf(runs, Ideas)) != 1 {
		t.Fatalf("the ideas page reads the hypotheses run records: %+v %v", runs, err)
	}
}

func TestAHiddenResultSaysWhy(t *testing.T) {
	failedJudge := Run{State: stateSucceeded, Judge: &Judge{Name: "ari", Value: 0.772, Bar: 0.8}}
	cases := map[string]*Run{
		"Not run yet on version 2":           nil,
		"No forecast: this data has no time": {State: stateSkipped, Skip: "No forecast: this data has no time column."},
		"The last run failed":                {State: "failed", Skip: `{"AllocatedCapacity":2}`},
		"group stability (the same groups when the data is split) is 0.77, under the bar of 0.80": &failedJudge,
	}
	for want, r := range cases {
		if got := Hidden(r, 2); !strings.Contains(got, want) {
			t.Fatalf("%+v: %q", r, got)
		}
	}
	if got := Hidden(&Run{State: stateSucceeded, Judge: &Judge{Name: "wape_gain", Value: 0.23, Bar: 0.1, Passed: true}}, 2); got != "" {
		t.Fatalf("a passed run hid %q", got)
	}
}

func TestPageSQLReadsOneRunOfOneVersion(t *testing.T) {
	for _, f := range Order {
		sql := PageSQL("nyc_yellow", 2, f, "r1")
		if !strings.Contains(sql, "_dataset_version = 2 AND run_id = 'r1'") {
			t.Fatalf("%s: %s", f, sql)
		}
		if f != Ideas && !strings.Contains(sql, "judge_passed") {
			t.Fatalf("%s reads rows its judge did not pass: %s", f, sql)
		}
	}
}

func windowInsideWindow(sql string) bool {
	up := strings.ToUpper(sql)
	for i := strings.Index(up, "OVER ("); i >= 0; {
		start, depth := i+len("OVER ("), 1
		j := start
		for ; j < len(up) && depth > 0; j++ {
			switch up[j] {
			case '(':
				depth++
			case ')':
				depth--
			}
		}
		if strings.Contains(up[start:j], " OVER") {
			return true
		}
		next := strings.Index(up[start:], "OVER (")
		if next < 0 {
			break
		}
		i = start + next
	}
	return false
}

func TestNoPageOrOutputQueryNestsAWindowInsideAWindowSpec(t *testing.T) {
	if !windowInsideWindow(`row_number() OVER (ORDER BY max(at) OVER () DESC)`) {
		t.Fatal("the check misses a nested window")
	}
	for _, f := range Order {
		for _, sql := range []string{PageSQL("nyc_yellow", 2, f, "r1"), outputSQL("nyc_yellow", 2, Run{Finder: f, RunID: "r1"})} {
			if windowInsideWindow(sql) {
				t.Fatalf("%s nests a window inside a window spec, which Athena refuses (NESTED_WINDOW): %s", f, sql)
			}
		}
	}
}

func TestAnAtMostCheckAndABaselineOnlyForecastSayWhatTheyMean(t *testing.T) {
	if got := CheckText(&Judge{Name: "move", Value: 0, Bar: 1, Passed: true}); got != "The check: how far a change point moves when one period is left out is 0 periods; the bar is at most 1 period. It passed, so the result shows on the Summary." {
		t.Fatalf("move check %q", got)
	}
	if got := Hidden(&Run{State: stateSucceeded, Judge: &Judge{Name: "baseline_only", Bar: 0.1}}, 1); !strings.Contains(got, "too short to test a model") {
		t.Fatalf("baseline only %q", got)
	}
}

func TestAShareChangeReadsAsAPercentAndNamesItsWindow(t *testing.T) {
	rows := []readout.Row{{"change", "outcome_share", "month", "2020-01-01", "0.0043", "0.0020", "", "", "", "2013-02-01", ""}}
	p := BuildPage(Changes, passedRun(Changes), rows, nil, "is_fraud", "")
	if len(p.Found) != 1 || p.Found[0] != "The share of fraud rows fell 53.5% from Jan 2020: on average 0.43% before it, since Feb 2013, and 0.20% after it, until the end of the data." {
		t.Fatalf("found %q", p.Found)
	}
}

func TestAOneSeriesForecastWithNoPeakShowsItsForecastByTheNoun(t *testing.T) {
	if sql := PageSQL("fin_trans", 2, Forecast, "r1"); !strings.Contains(sql, "WHERE peak OR NOT has_peak") || strings.Contains(sql, "AND peak AND") {
		t.Fatalf("sql %s", sql)
	}
	rows := []readout.Row{
		{"amount", "all", "day", "1999-01-01 00:00:00.000 UTC", "6012345.4", "5100000", "6900000", "5800000"},
		{"count", "all", "day", "1999-01-01 00:00:00.000 UTC", "1234.4", "1100", "1400", ""},
	}
	p := BuildPage(Forecast, passedRun(Forecast), rows, nil, "", "transaction")
	if len(p.Found) != 2 || p.Found[0] != "All rows, Fri 1 Jan 1999: 6,012,345 in amount expected (80% range 5,100,000 to 6,900,000); the same day a week before (Fri 25 Dec 1998, in the month before, so it may not compare) had 5,800,000." ||
		p.Found[1] != "All rows, Fri 1 Jan 1999: 1,234 transactions expected (80% range 1,100 to 1,400)." {
		t.Fatalf("found %q", p.Found)
	}
}

func TestAChangeCountsByTheNounAndWritesItsBandInWords(t *testing.T) {
	rows := []readout.Row{
		{"change", "transactions", "week", "2017-11-20", "100", "252.8", "", "", "", "", ""},
		{"count_part", "transactions", "week", "2017-11-20", "", "", "amount_band", "1000.00 to 10000.00", "76.4"},
	}
	p := BuildPage(Changes, passedRun(Changes), rows, nil, "", "order line")
	if len(p.Found) != 2 || !strings.HasPrefix(p.Found[0], "Order lines rose 152.8% from the week of 20 Nov 2017") || p.Found[1] != "Amount band 1,000 to 10,000 holds 50.0% of the largest change." {
		t.Fatalf("found %q", p.Found)
	}
}

func TestAReadingsPageWritesEachDayInItsUnit(t *testing.T) {
	got := forecastLines([]readout.Row{{"value", "TMAX", "element_day", "2026-12-14 00:00:00.000 UTC", "82", "40", "120", "60"}}, nil, "")
	if len(got) != 1 || got[0] != "Daily max temperature, Mon 14 Dec 2026: 8.2 °C expected (80% range 4.0 °C to 12.0 °C); the same day last week had 6.0 °C." {
		t.Fatalf("forecast %q", got)
	}
	row := readout.Row{"time", "PRCP", "1948-07-26 00:00:00.000 UTC", "element", "", "1250", "20"}
	if line := timeLine(row, nil); len(line) != 1 || line[0] != "Rain, Mon 26 Jul 1948: 125 mm against 2 mm expected." {
		t.Fatalf("unusual %q", line)
	}
}
