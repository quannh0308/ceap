package findings

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// fixtureRuns are run records shaped like jobs/src/ceap_jobs/find/common.py run_item, for the I0 fixture version 3.
func fixtureRuns(passed bool) []json.RawMessage {
	var out []json.RawMessage
	for _, f := range []string{Forecast, Segments, Anomalies, Changes, Ideas} {
		body, _ := json.Marshal(Run{Dataset: "fx", Version: 3, Finder: f, RunID: "run-fixture", Rows: 2, At: "2026-12-19T10:00:00Z", State: stateSucceeded,
			Judge: &Judge{Name: "j", Value: 0.9, Bar: 0.8, Passed: passed || f != Forecast}})
		out = append(out, body)
	}
	old, _ := json.Marshal(Run{Dataset: "fx", Version: 3, Finder: Forecast, RunID: "run-old", At: "2026-12-18T10:00:00Z", State: stateSucceeded, Judge: &Judge{Passed: true}})
	skip, _ := json.Marshal(Run{Dataset: "fx", Version: 3, Finder: "ignored", RunID: "x", State: stateSkipped, Skip: "nope"})
	return append(out, old, skip)
}

type runList []json.RawMessage

func (l runList) ListModelRuns(context.Context, string, int) ([]json.RawMessage, error) {
	return l, nil
}

// fixtureTables answers each finder query with rows from the I0 fixture outputs (jobs/tests/find/fixtures/find_*.parquet).
type fixtureTables struct{ sql []string }

func (f *fixtureTables) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	f.sql = append(f.sql, sql)
	switch {
	case strings.Contains(sql, "__find_forecast"):
		return []readout.Row{{"rides", "237", "2015-11-24 18:00:00.000 UTC", "151.0", "1"}}, nil
	case strings.Contains(sql, "__find_segments"):
		return []readout.Row{{"zone", "Daytime office", "40"}, {"zone", "Night life", "35"}, {"zone", "Airport", "4"}}, nil
	case strings.Contains(sql, "__find_anomalies"):
		return []readout.Row{{"entity_summary", "", "", "card", "", "", "3", "120", "0.667", "1"}, {"time", "237 at 18", "2015-10-14 18:00:00.000 UTC", "", "900.0", "150.0", "", "", "", "1"}}, nil
	case strings.Contains(sql, "__find_changes"):
		return []readout.Row{{"change", "rides", "month", "2015-09-01", "100.0", "80.0", "", "", ""}, {"count_part", "", "", "", "", "", "place", "237", "-4.0"}}, nil
	case strings.Contains(sql, "__hypotheses"):
		return []readout.Row{{"After July 2015 weekday evening rides fell 12%."}}, nil
	}
	return nil, nil
}

var fixtureZones = cube.ZoneNames{"237": {Name: "Upper East Side South", Borough: "Manhattan"}}

func buildFixture(t *testing.T, passed bool) (Findings, *fixtureTables) {
	t.Helper()
	ctx := context.Background()
	runs, err := ReadRuns(ctx, runList(fixtureRuns(passed)), "fx", 3)
	if err != nil {
		t.Fatal(err)
	}
	q := &fixtureTables{}
	out, err := ReadOutputs(ctx, q, "fx", 3, runs)
	if err != nil {
		t.Fatal(err)
	}
	out.Label = "fraud"
	return Build(runs, out, fixtureZones), q
}

func TestTheCardHoldsAtMostFourNamedSentencesFromPassedFinders(t *testing.T) {
	f, q := buildFixture(t, true)
	if len(f.Items) != MaxItems {
		t.Fatalf("%d items: %+v", len(f.Items), f.Items)
	}
	want := []string{
		"After July 2015 weekday evening rides fell 12%.",
		"The forecast's busiest hour ahead: Upper East Side South (Manhattan) on Tue 24 Nov 2015 at 18:00, with 151 rides expected.",
		"Three kinds of zones: Daytime office, Night life and Airport.",
		"3 of 120 cards look unusual; 2 of them have fraud rows.",
	}
	for i, w := range want {
		if f.Items[i].Text != w {
			t.Errorf("item %d: %q, want %q", i, f.Items[i].Text, w)
		}
		if strings.Contains(f.Items[i].Text, "237") || f.Items[i].Link == "" || f.Items[i].Chip == "" {
			t.Errorf("item %d shows an id or lacks a chip or link: %+v", i, f.Items[i])
		}
	}
	if !f.Items[1].Place || f.Items[2].Chip != "Groups, stable 0.9" {
		t.Errorf("forecast place %v, groups chip %q", f.Items[1].Place, f.Items[2].Chip)
	}
	for _, sql := range q.sql {
		if !strings.Contains(sql, "run_id = 'run-fixture'") || !strings.Contains(sql, "_dataset_version = 3") {
			t.Errorf("query reads another run or version: %s", sql)
		}
	}
	if len(f.Runs) != 5 || f.Runs[0].RunID != "run-fixture" {
		t.Errorf("newest runs %+v", f.Runs)
	}
}

func TestAFinderWhoseJudgeFailedShowsNoItem(t *testing.T) {
	f, q := buildFixture(t, false)
	for _, it := range f.Items {
		if it.Finder == Forecast {
			t.Fatalf("a failed forecast shows: %+v", it)
		}
	}
	for _, sql := range q.sql {
		if strings.Contains(sql, "__find_forecast") {
			t.Errorf("a failed run's table was read: %s", sql)
		}
	}
	if f.Items[len(f.Items)-1].Finder != Changes || !strings.Contains(f.Items[len(f.Items)-1].Text, "Rides fell 20.0% from Sep 2015: on average 100 a day before it, since the start of the data, and 80 a day after it, until the end of the data; Upper East Side South (Manhattan) holds 20.0% of the change.") {
		t.Errorf("changes item %+v", f.Items[len(f.Items)-1])
	}
}

func TestASkippedFinderGivesItsReasonAndNoItem(t *testing.T) {
	runs := []Run{{Dataset: "telco", Version: 1, Finder: Forecast, State: stateSkipped, Skip: "No forecast: this data has no time column.", At: "2026-12-19T10:00:00Z"}}
	f := Build(runs, Outputs{}, nil)
	if len(f.Items) != 0 || len(f.Skipped) != 1 || f.Skipped[0].Reason != "No forecast: this data has no time column." {
		t.Fatalf("%+v", f)
	}
}

func TestAnUnusualHourNamesItsZoneWhenNoEntityWasFlagged(t *testing.T) {
	u := &Unusual{HasTime: true, TimeFlags: 1, Series: "237 at 18", At: time.Date(2015, 10, 14, 18, 0, 0, 0, time.UTC), Value: 900, Expected: 150}
	item, ok := anomaliesItem(Outputs{Unusual: u}, fixtureZones)
	if !ok || item.Text != "1 unusual hour; the largest: Upper East Side South (Manhattan) on 14 Oct 2015 at 18:00, 900 against 150 expected." || !item.Place {
		t.Fatalf("%+v", item)
	}
}

func TestTheStoredCardIsReadOnlyForItsVersion(t *testing.T) {
	b := memBlobs{}
	ctx := context.Background()
	if err := Store(ctx, b, Findings{Dataset: "fx", Version: 3, Items: []Item{{Text: "x"}}}, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := Read(ctx, b, "fx", 3); !ok {
		t.Error("version 3 not read")
	}
	if _, ok, _ := Read(ctx, b, "fx", 4); ok {
		t.Error("version 3's card read for version 4")
	}
}

func TestABadRunIDIsNeverQueried(t *testing.T) {
	body, _ := json.Marshal(Run{Dataset: "fx", Version: 3, Finder: Forecast, RunID: "x'; DROP", State: stateSucceeded, Judge: &Judge{Passed: true}})
	runs, _ := ReadRuns(context.Background(), runList{body}, "fx", 3)
	if len(runs) != 0 {
		t.Fatalf("%+v", runs)
	}
}

type memBlobs map[string][]byte

func (m memBlobs) PutBlob(_ context.Context, pk, sk string, body []byte, _ time.Time) error {
	m[pk+"/"+sk] = body
	return nil
}

func (m memBlobs) GetBlob(_ context.Context, pk, sk string) (body []byte, found bool, err error) {
	b, ok := m[pk+"/"+sk]
	return b, ok, nil
}

func TestAGroupNameSaysItsHoursInWordsAndALabelReadsWithoutIs(t *testing.T) {
	if got := GroupName("High rides weekday h00, high rides weekend h01"); got != "High weekday rides at 00:00, high weekend rides at 01:00" {
		t.Fatalf("group name %q", got)
	}
	if got := GroupName("High amount e1, low code vydaj"); got != "More payments of 10 to 100, fewer VYDAJ payments" {
		t.Fatalf("card group name %q", got)
	}
	if LabelWord("is_fraud") != "fraud" || LabelWord("churned") != "churned" {
		t.Fatalf("label words %q %q", LabelWord("is_fraud"), LabelWord("churned"))
	}
	if where, _ := placeOf("WARN at 0", nil); where != "WARN lines" {
		t.Fatalf("a level series reads %q", where)
	}
}

func TestAChangeWithNoPartsSaysSoInItsChipAndNamesItsWeek(t *testing.T) {
	it, ok := changesItem(Outputs{Change: &Change{Measure: "rides", Grain: "week", At: time.Date(2015, 5, 18, 0, 0, 0, 0, time.UTC), Before: 433258, After: 410772}}, nil)
	if !ok || it.Chip != "What changed" || it.Text != "Rides fell 5.2% from the week of 18 May 2015: on average 433,258 a day before it, since the start of the data, and 410,772 a day after it, until the end of the data." {
		t.Fatalf("change item %+v", it)
	}
}

func TestGroupNamesWithCommasPartWithSemicolons(t *testing.T) {
	if got := joinNames([]string{"Low tenure, high monthly charges", "High total charges, high tenure"}); got != "Low tenure, high monthly charges; and high total charges, high tenure" {
		t.Fatalf("names %q", got)
	}
}

func TestOlistsUnusualDayIsADayOfOrderLinesAndItsChangeCountsOrderLines(t *testing.T) {
	u := &Unusual{HasTime: true, TimeFlags: 36, Grain: "day", Series: "all", At: time.Date(2017, 11, 24, 0, 0, 0, 0, time.UTC), Value: 1366, Expected: 223.17}
	item, ok := anomaliesItem(Outputs{Unusual: u, Noun: "order line"}, nil)
	if !ok || item.Text != "36 unusual days; the largest: 24 Nov 2017, 1,366 order lines against 223.2 expected." || item.Chip != "Unusual days" {
		t.Fatalf("%+v", item)
	}
	c := &Change{Measure: "transactions", Grain: "week", At: time.Date(2017, 11, 20, 0, 0, 0, 0, time.UTC), Before: 165.86, After: 419.36, Dimension: "type", HasPart: true, PartValue: 253.5}
	it, ok := changesItem(Outputs{Change: c, Noun: "order line"}, nil)
	if !ok || !strings.HasPrefix(it.Text, "Order lines rose 152.8% from the week of 20 Nov 2017") || strings.Contains(it.Text, "holds") || it.Chip != "What changed" {
		t.Fatalf("%+v", it)
	}
}

func TestReadingsReadInTheirUnitsWithTheirElementsWords(t *testing.T) {
	out := Outputs{
		Peak:    &Peak{Measure: "value", Series: "TMAX", At: time.Date(2026, 12, 14, 0, 0, 0, 0, time.UTC), Value: 82},
		Unusual: &Unusual{HasTime: true, TimeFlags: 312, Grain: "element_day", Series: "TMAX", At: time.Date(1948, 7, 26, 0, 0, 0, 0, time.UTC), Value: 361, Expected: 290},
	}
	f, _ := forecastItem(out, nil)
	u, _ := anomaliesItem(out, nil)
	if f.Text != "The forecast's highest daily max temperature ahead: 8.2 °C on Mon 14 Dec 2026." {
		t.Fatalf("forecast %q", f.Text)
	}
	if u.Text != "312 unusual days; the largest: daily max temperature on 26 Jul 1948, 36.1 °C against 29.0 °C expected." {
		t.Fatalf("unusual %q", u.Text)
	}
}

func TestAForecastOfPastDaysSaysWhichDaysItCoversAndAnUnknownSeriesIsLeftOut(t *testing.T) {
	now = func() time.Time { return time.Date(2026, 12, 22, 0, 0, 0, 0, time.UTC) }
	defer func() { now = time.Now }()
	day := func(d int) time.Time { return time.Date(2017, 1, d, 0, 0, 0, 0, time.UTC) }
	zone := Outputs{Peak: &Peak{Measure: "rides", Series: "161", At: day(3).Add(18 * time.Hour), Value: 797, First: day(1), Last: day(7).Add(23 * time.Hour)}}
	f, _ := forecastItem(zone, nil)
	if !strings.HasPrefix(f.Text, "The forecast's busiest hour is") || !strings.Contains(f.Text, "797") || !strings.HasSuffix(f.Text, "; it covers 1 Jan 2017 to 7 Jan 2017, the days just after the data ends, not the days ahead.") {
		t.Fatalf("%q", f.Text)
	}
	if _, ok := forecastItem(Outputs{Peak: &Peak{Measure: "value", Series: "WDF2", At: day(3), Value: 261}}, nil); ok {
		t.Fatal("a wind direction series reads as a forecast line")
	}
	if got := forecastLines([]readout.Row{{"value", "WDF2", "element_day", "2026-12-13 00:00:00.000 UTC", "261", "200", "300", ""}}, nil, ""); len(got) != 0 {
		t.Fatalf("%q", got)
	}
}

func TestGroupsWhoseNamesHoldCommasNameTheLargestInOneSentence(t *testing.T) {
	out := Outputs{Groups: []Group{{Kind: "zone", Name: "high rides weekday h00, high rides weekend h01", Size: 98},
		{Kind: "zone", Name: "high rides weekend h18, high rides weekday h18", Size: 93}, {Kind: "zone", Name: "high rides weekday h06, high rides weekend h07", Size: 73}}}
	item, _ := segmentsItem(out, nil)
	if strings.Contains(item.Text, ";") || !strings.HasPrefix(item.Text, "Of three kinds of zones, the largest, 98 zones, have high") {
		t.Fatalf("%q", item.Text)
	}
}
