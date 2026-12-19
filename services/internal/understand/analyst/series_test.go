package analyst

import (
	"fmt"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

func TestABriefOnlyPlanIsReadFromTheCutWithoutItsOwnSpan(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	seen := askceap.Plan{Table: taxiCube, Grain: "month", Measures: []askceap.Measure{{Name: "rides", Measure: "rows"}}, Groups: []string{"month"},
		Filters: []askceap.Filter{{Column: "month", Op: "between", Value: []any{"2014-07", "2015-02"}}}, Limit: 10}
	unseen := seen
	unseen.Filters = []askceap.Filter{from("month", "2015-07")}
	r.series(t, k.Scope, unseen, []string{"2015-07", "1000", "1000"}, []string{"2016-06", "800", "800"})
	if got := checkOne(t, k, planIdea("Rides keep falling.", ExpectDown, seen)); got.Verdict != VerdictHeld {
		t.Fatalf("a plan over the brief's months should be read from the cut on, got %+v", got)
	}
}

func TestAPlanByHourMovesToAGrainWithMonths(t *testing.T) {
	k := checker(taxiScope(), newRunner())
	p := k.timeSeries(askceap.Plan{Table: taxiCube, Grain: "hour_day", Measures: []askceap.Measure{{Name: "fpm", Measure: "rows"}}, Groups: []string{"hour"},
		Filters: []askceap.Filter{{Column: "hour", Op: "between", Value: []any{0, 4}}}, Limit: 10})
	if p.Grain != "base" || len(p.Groups) != 1 || p.Groups[0] != "month" || p.Limit != askceap.MaxLimit {
		t.Fatalf("want the base grain by month, got %+v", p)
	}
	year := k.timeSeries(yearPlan(taxiCube, "month"))
	if year.Groups[0] != "month" {
		t.Fatalf("a cube plan by year on a month grain reads months, got %+v", year)
	}
}

func TestBandsAreTheYearOnYearRangeBeforeTheCut(t *testing.T) {
	var cells []Cell
	for i := range 36 {
		rows := int64(1000)
		if i%12 == 3 {
			rows = 1100
		}
		if i >= 12 {
			rows = rows * 9 / 10
		}
		cells = append(cells, Cell{Grain: GrainMonth, At: monthAt(2013, i), Rows: rows, Values: map[string]float64{"fare": float64(rows) * 2}})
	}
	b := Bands(cells, "2015-01-01")
	got, ok := b["rows"]
	if !ok || got.Months < 6 || got.LowPct != -10 || got.HighPct != -10 {
		t.Fatalf("want a -10%% band on rows, got %+v (%v)", got, ok)
	}
	if _, ok := b["mean:fare"]; !ok {
		t.Fatalf("want a band on the mean, got %v", b)
	}
	if Bands(cells, "") != nil {
		t.Fatal("no cut, no bands")
	}
}

func monthAt(year, i int) string { return fmt.Sprintf("%d-%02d", year+i/12, i%12+1) }

func TestAFilterTheGrainDoesNotKeepMovesThePlanAndAnEmptyOpIsEqual(t *testing.T) {
	k := checker(taxiScope(), newRunner())
	p := k.timeSeries(askceap.Plan{Table: taxiCube, Grain: "month", Measures: []askceap.Measure{{Name: "night", Measure: "rows"}}, Groups: []string{"month"},
		Filters: []askceap.Filter{{Column: "extra", Op: "=", Value: "night"}}})
	if p.Grain != "base" || p.Groups[0] != "month" {
		t.Fatalf("want the base grain by month, got %+v", p)
	}
	c := Check{Finder: &FinderRead{Finder: "anomalies", Dataset: "nyc_yellow", Filters: []askceap.Filter{{Column: "entity_kind", Value: "zone"}}}, Expect: ExpectUp}
	if err := c.validate(KindFlag); err != nil || c.Finder.Filters[0].Op != "=" {
		t.Fatalf("an empty op reads as =: %v %+v", err, c.Finder.Filters)
	}
}
