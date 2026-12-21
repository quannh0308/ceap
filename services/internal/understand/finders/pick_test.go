package finders

import (
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

type fixture struct {
	Dataset string                  `json:"dataset"`
	Version int                     `json:"version"`
	Rows    int64                   `json:"rows"`
	Key     []string                `json:"key"`
	Time    string                  `json:"time"`
	PII     []string                `json:"pii"`
	Columns []dataset.ColumnProfile `json:"columns"`
}

// pickDev picks the finders of a dev profile saved on 2026-12-18, the same files the cube tests read.
func pickDev(t *testing.T, id string) Picked {
	t.Helper()
	raw, err := os.ReadFile("../cube/testdata/" + id + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	tb := business.Table{Dataset: f.Dataset, Version: f.Version, Rows: f.Rows, Key: f.Key, Time: f.Time, Columns: f.Columns,
		Notes: &business.Notes{PII: f.PII, Personal: map[string]string{}}}
	return Pick(Input{Table: tb, Plan: PlanOf(tb), Cells: 1000})
}

func reasons(p Picked, finder string) []string {
	var out []string
	for _, s := range p.Skips {
		if s.Finder == finder {
			out = append(out, s.Reason)
		}
	}
	return out
}

func TestTelcoChurnSkipsEveryTimeFinderAndSaysWhy(t *testing.T) {
	p := pickDev(t, "ibm_telco_churn")
	for _, f := range []string{Forecast, Changes} {
		if slices.Contains(p.Run, f) {
			t.Fatalf("%s ran on data with no time column: %+v", f, p)
		}
	}
	if p.TimeAnomaly {
		t.Fatal("the time anomaly ran on data with no time column")
	}
	want := map[string]string{
		Forecast:  "No forecast: this data has no time column.",
		Anomalies: "No unusual days: this data has no time column.",
		Changes:   "No change finder: this data has no time column.",
	}
	for f, w := range want {
		if got := reasons(p, f); !slices.Contains(got, w) {
			t.Errorf("%s reasons = %q, want %q", f, got, w)
		}
	}
	if !slices.Contains(p.Run, Segments) || p.EntityKind != "customer" || !p.Personal || !p.Profiles {
		t.Fatalf("telco customers should be grouped from a personal profile: %+v", p)
	}
	wantNotRun := []Skip{{Finder: Forecast, Reason: want[Forecast]}, {Finder: Changes, Reason: want[Changes]}}
	if !slices.Equal(p.NotRun, wantNotRun) {
		t.Fatalf("not run %+v", p.NotRun)
	}
}

func TestAFinderWithBothHalvesSkippedGetsOneRecord(t *testing.T) {
	p := Pick(Input{Table: business.Table{Rows: 10}, Plan: cube.Plan{Dataset: "x", Shape: cube.ShapeSnapshot}})
	i := slices.IndexFunc(p.NotRun, func(s Skip) bool { return s.Finder == Anomalies })
	if len(p.NotRun) != 4 || i < 0 || p.NotRun[i].Reason != "No unusual days: this data has no time column. No unusual entities: the data needs at least 30 zones, cards, customers or templates." {
		t.Fatalf("not run %+v", p.NotRun)
	}
}

func TestHdfsGetsTheBaselineOnlyAndNoChangeFinder(t *testing.T) {
	p := pickDev(t, "hdfs_1b")
	if p.Weeks != 13 || !slices.Contains(p.Run, Forecast) {
		t.Fatalf("hdfs_1b holds 13 weeks and should forecast: %+v", p)
	}
	if p.Baseline != "Baseline only: 13 weeks of data, a model needs 20." {
		t.Fatalf("baseline label = %q", p.Baseline)
	}
	if got := reasons(p, Changes); len(got) != 1 || got[0] != "No change finder: 13 weeks of data, it needs 24." {
		t.Fatalf("change reasons = %q", got)
	}
	if !p.TimeAnomaly || p.EntityKind != "template" {
		t.Fatalf("hdfs_1b templates and lines per hour should be judged: %+v", p)
	}
}

func TestTaxiRunsEveryFinderOnItsZones(t *testing.T) {
	p := pickDev(t, "nyc_yellow")
	if !slices.Equal(p.Run, All) || p.Baseline != "" || len(p.Skips) != 0 {
		t.Fatalf("nyc_yellow should run all four finders with a model forecast: %+v", p)
	}
	if p.EntityKind != "zone" || p.Personal || !p.Profiles || p.Weeks < ModelWeeks {
		t.Fatalf("zones are not personal and need profiles: %+v", p)
	}
}

func TestCardsWinOverTheirUsers(t *testing.T) {
	p := pickDev(t, "card_history")
	if p.Entity != "card" || p.EntityKind != "card" || !p.Personal || !slices.Contains(p.Run, Segments) {
		t.Fatalf("card_history should group its cards: %+v", p)
	}
	if p.Weeks != 8 || p.Baseline != "Baseline only: 8 weeks of data, a model needs 20." {
		t.Fatalf("the saved 8-week sample should get the baseline only: %+v", p)
	}
}

func TestThePayerIsAPersonalKey(t *testing.T) {
	p := pickDev(t, "paysim_full")
	if p.Entity != "name_orig" || !p.Personal {
		t.Fatalf("the payer should be a personal key: %+v", p)
	}
}

func TestPaySimHourlyStepsAreTooShortForTheTimeModels(t *testing.T) {
	p := pickDev(t, "paysim_full")
	if p.Weeks != 1 || slices.Contains(p.Run, Forecast) || slices.Contains(p.Run, Changes) {
		t.Fatalf("steps 500 to 743 are 244 hours, 1 week: %+v", p)
	}
	if got := reasons(p, Segments); len(got) != 1 || got[0] != "No groups: about 1.0 rows per sender, groups need 20." {
		t.Fatalf("segments reasons = %q", got)
	}
}

func TestATableWithNoShapeRunsNothing(t *testing.T) {
	p := pickDev(t, "telco_sessions")
	if len(p.Run) != 0 || len(p.Skips) != len(All) || p.Profiles {
		t.Fatalf("no shape should skip every finder: %+v", p)
	}
	for _, s := range p.Skips {
		if !strings.HasSuffix(s.Reason, "fit no trip, customer, transaction, log or measurement shape.") {
			t.Fatalf("reason %q", s.Reason)
		}
	}
}

func TestFewEntitiesOrThinRowsSkipTheGroups(t *testing.T) {
	lo, hi := "2015-01-01 00:00:00", "2016-12-31 23:00:00"
	tb := business.Table{Dataset: "rides", Version: 1, Rows: 500, Columns: []dataset.ColumnProfile{
		{Name: "pickup", Type: "timestamp", Min: &lo, Max: &hi},
		{Name: "zone", Type: "int", DistinctCount: 40},
	}}
	plan := cube.Plan{Dataset: "rides", Version: 1, Shape: cube.ShapeTrip, Time: "pickup", Place: "zone"}
	p := Pick(Input{Table: tb, Plan: plan})
	if got := reasons(p, Segments); len(got) != 1 || got[0] != "No groups: about 12.5 rows per zone, groups need 20." {
		t.Fatalf("segments reasons = %q", got)
	}
	if got := reasons(p, Anomalies); len(got) != 2 || got[0] != "No unusual days: about 0 rows a day, a series needs 20." ||
		got[1] != "No unusual entities: about 12.5 rows per zone, a profile needs 20." {
		t.Fatalf("anomaly reasons = %q", got)
	}
	tb.Columns[1].DistinctCount = 12
	p = Pick(Input{Table: tb, Plan: plan})
	if got := reasons(p, Segments); len(got) != 1 || got[0] != "No groups: 12 zones, groups need at least 30." {
		t.Fatalf("segments reasons = %q", got)
	}
	if p.EntityAnomaly || slices.Contains(p.Run, Anomalies) {
		t.Fatalf("12 zones and thin days should run no anomaly finder: %+v", p)
	}
}

func TestOneWeekReadsInTheSingular(t *testing.T) {
	lo, hi := "2020-01-01", "2020-01-07"
	tb := business.Table{Rows: 10_000, Columns: []dataset.ColumnProfile{{Name: "at", Type: "date", Min: &lo, Max: &hi}}}
	p := Pick(Input{Table: tb, Plan: cube.Plan{Dataset: "x", Shape: cube.ShapeTransaction, Time: "at"}})
	if got := reasons(p, Forecast); len(got) != 1 || got[0] != "No forecast: 1 week of data, a forecast needs 8." {
		t.Fatalf("forecast reasons = %q", got)
	}
	if p.Dataset != "x" || reasons(p, Segments)[0] != "No groups: this data has no zone, card, customer or template to group." {
		t.Fatalf("picked %+v", p)
	}
}

func TestATransactionTableIsProfiledByItsOwnAccountIdAndNamesIt(t *testing.T) {
	tb := business.Table{Dataset: "fin_trans", Version: 2, Rows: 1000, Columns: []dataset.ColumnProfile{
		{Name: "account", Type: "int", DistinctCount: 7665},
		{Name: "account_id", Type: "int", DistinctCount: 4500},
		{Name: "fk_account_account_id", Type: "bigint", DistinctCount: 4500},
	}}
	if got := namedEntity(tb, cube.Plan{}); got != "account_id" || entityKind(got) != "account" {
		t.Fatalf("entity %q kind %q", got, entityKind(got))
	}
}

func TestSubscribersWithAChurnFlagGroupTheirCustomers(t *testing.T) {
	p := pickDev(t, "telco_subscribers")
	if p.Shape != cube.ShapeSnapshot || p.Entity != "subscriber_id" || !slices.Contains(p.Run, Segments) || !p.EntityAnomaly {
		t.Fatalf("picked %+v", p)
	}
	for _, s := range p.Skips {
		if strings.Contains(s.Reason, "fit no trip") {
			t.Fatalf("skip %+v", s)
		}
	}
}

func TestReadingsOfOneStationRunTheForecastUnusualDaysAndChangesButNoGroups(t *testing.T) {
	p := pickDev(t, "weather_central_park")
	if p.Shape != cube.ShapeMeasure || !slices.Equal(p.Run, []string{Forecast, Anomalies, Changes}) || !p.TimeAnomaly || p.EntityAnomaly || p.Weeks < 8000 {
		t.Fatalf("picked %+v", p)
	}
	if len(p.NotRun) != 1 || p.NotRun[0].Reason != "No groups: the readings come from 1 station, groups need at least 30." {
		t.Fatalf("not run %+v", p.NotRun)
	}
	if many := pickDev(t, "noaa_2023"); many.Shape != cube.ShapeMeasure || many.Weeks != 52 {
		t.Fatalf("noaa %+v", many)
	}
}

func TestNoOtherDevTableReadsAsReadings(t *testing.T) {
	for _, id := range []string{"card_history", "fhv_trips", "fin_account", "fin_trans", "hdfs_1b", "ibm_telco_churn", "nyc_yellow", "paysim_full", "telco_sessions", "telco_subscribers"} {
		if p := pickDev(t, id); p.Shape == cube.ShapeMeasure {
			t.Errorf("%s reads as readings", id)
		}
	}
}
