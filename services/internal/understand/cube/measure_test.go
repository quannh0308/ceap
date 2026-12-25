package cube

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func sp(s string) *string { return &s }

func weatherTable(stations int64, from, to string) business.Table {
	return business.Table{Dataset: "wx", Version: 2, Rows: 466034, Key: []string{"date"}, Columns: []dataset.ColumnProfile{
		{Name: "id", Type: "string", DistinctCount: stations, TopValues: []dataset.TopValue{{Value: "USW00094728", Count: 466034}}},
		{Name: "date", Type: "bigint", DistinctCount: 57000, Min: sp(from), Max: sp(to)},
		{Name: "element", Type: "string", DistinctCount: 59},
		{Name: "data_value", Type: "bigint", DistinctCount: 2000},
		{Name: "q_flag", Type: "string", DistinctCount: 5, NullCount: 460000},
	}}
}

func TestReadingsByStationAndDayReadAsMeasurementsFromTheirColumns(t *testing.T) {
	tbl := weatherTable(1, "18690101", "20261211")
	if got := Shape(tbl); got != ShapeMeasure {
		t.Fatalf("shape = %q", got)
	}
	p, ok := BuildPlan(tbl)
	if !ok || p.Time != "date" || p.TimeKind != TimeDayNumber || p.Type != "element" || p.Place != "id" || p.Measures[0] != "data_value" || p.PlaceName != "USW00094728" {
		t.Fatalf("plan = %+v", p)
	}
	if d := SpanDays(tbl, p); d != 57688 {
		t.Fatalf("span = %d", d)
	}
	trip := weatherTable(1, "18690101", "20261211")
	trip.Columns[3].Name = "fare_amount"
	if Shape(trip) == ShapeMeasure {
		t.Fatal("a table with a fare and no value is not readings")
	}
	notDays := weatherTable(1, "1", "99")
	if Shape(notDays) != "" {
		t.Fatal("a number that is no yyyymmdd day is no time")
	}
}

func TestTheLongestHistoryTellsTheReadingsStory(t *testing.T) {
	year := weatherTable(44415, "20230101", "20231231")
	year.Dataset, year.Rows = "noaa", 38294489
	long := weatherTable(1, "18690101", "20261211")
	p, ok := LongestMeasure([]business.Table{year, long})
	if !ok || p.Dataset != "wx" {
		t.Fatalf("plan = %+v", p)
	}
}

func TestTheReadingsStoryNamesTheYearsExtremesRainSnowAndTheDecades(t *testing.T) {
	p, _ := BuildPlan(weatherTable(1, "18690101", "20261211"))
	var year []readout.Row
	for i, v := range []string{"300", "352", "361", "349", "200"} {
		year = append(year, readout.Row{"TMAX", "2025-06-2" + string(rune('1'+i)), v})
	}
	year = append(year, readout.Row{"TMIN", "2025-01-22", "-139"}, readout.Row{"TMIN", "2025-07-01", "220"},
		readout.Row{"PRCP", "2025-03-01", "0"}, readout.Row{"PRCP", "2025-03-02", "125"}, readout.Row{"PRCP", "2025-03-03", "30"},
		readout.Row{"SNOW", "2025-02-01", "0"}, readout.Row{"SNOW", "2025-02-02", "59"})
	q := &fakeCube{answers: []answer{
		{all: []string{"min(day), max(day)"}, rows: []readout.Row{{"1869-01-01", "2026-12-11"}}},
		{all: []string{"GROUP BY kind ORDER BY kind", "grain = 'kind'"}, rows: []readout.Row{{"PRCP", "57000", "57000"}, {"SNOW", "40000", "40000"}, {"TMAX", "57000", "57000"}, {"TMIN", "57000", "57000"}, {"WT01", "9000", "9000"}}},
		{all: []string{"day LIKE '2025-%'"}, rows: year},
		{all: []string{"substr(month, 1, 3)"}, rows: []readout.Row{{"187", "TMAX", "3650", "547500"}, {"201", "TMAX", "3600", "630000"}, {"202", "TMAX", "2000", "360000"}}},
	}}
	got, err := tellMeasure(context.Background(), q, p, p.Places)
	if err != nil {
		t.Fatal(err)
	}
	texts := map[string]string{}
	for _, s := range got {
		texts[s.ID] = s.Text
	}
	want := map[string]string{
		"kinds":     "Readings of 5 kinds from 1 Jan 1869 to 11 Dec 2026 at station USW00094728; the most kept: rain 25.9%",
		"extremes":  "In 2025 at station USW00094728 the hottest 3 days in a row, 22 Jun to 24 Jun, averaged 35.4 °C max; the hottest day was 23 Jun at 36.1 °C and the coldest night 22 Jan at -13.9 °C.",
		"days_prcp": "Rain fell on 2 of 3 days in 2025 at station USW00094728, 15.5 mm in all; the wettest day was 2 Mar with 12.5 mm.",
		"days_snow": "Snow fell on 1 of 2 days in 2025 at station USW00094728, 59 mm in all; the most on one day was 59 mm on 2 Feb.",
		"decades":   "The daily max temperature at station USW00094728 averaged 15.0 °C in the 1870s and 17.5 °C in the 2010s, 2.5 °C higher.",
	}
	for id, w := range want {
		if !strings.HasPrefix(texts[id], w) {
			t.Errorf("%s = %q, want %q", id, texts[id], w)
		}
	}
	if ReadingValue("TMAX", 352) != "35.2 °C" || ReadingValue("PRCP", 125) != "12.5 mm" || ReadingValue("X", 3) != "3.0" {
		t.Fatal("reading values")
	}
}

func TestAMeasurementStoryTellsTheYearTheFamilyNames(t *testing.T) {
	first, last := time.Date(1869, 1, 1, 0, 0, 0, 0, time.UTC), time.Date(2026, 12, 11, 0, 0, 0, 0, time.UTC)
	if NamedYear("NOAA 2023") != 2023 || NamedYear("noaa_2023") != 2023 || NamedYear("TLC 2024 01") != 2024 || NamedYear("Weather central park") != 0 {
		t.Fatal("named year")
	}
	if storyYear(2023, first, last) != 2023 || storyYear(0, first, last) != 2025 || storyYear(2026, first, last) != 2025 {
		t.Fatal("story year")
	}
}
