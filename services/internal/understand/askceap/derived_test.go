package askceap

import (
	"errors"
	"math"
	"strings"
	"testing"
)

func derivedScope() *Scope {
	s := taxiScope()
	s.Tables[0].Amount, s.Tables[0].Distance = "fare_amount", "trip_distance"
	s.Tables[0].Derived = DerivedFor(&s.Tables[0])
	return s
}

func hourPlan(measures ...Measure) Plan {
	return Plan{Table: "ds_nyc_yellow__cube", Grain: "hour_day", Measures: measures, Groups: []string{"hour"},
		Filters: []Filter{{Column: "day_type", Op: "=", Value: "weekday"}}, Limit: 24}
}

func TestATripCubeOffersEveryDerivedMeasure(t *testing.T) {
	s := derivedScope()
	if got := strings.Join(s.Tables[0].Derived, ","); got != "fare_per_mile,fare_per_minute,speed_mph" {
		t.Fatalf("derived %q", got)
	}
	if got := DerivedFor(&s.Tables[1]); len(got) != 0 {
		t.Fatalf("a base table offers %v", got)
	}
}

func TestTheDerivedTrapsAreRefused(t *testing.T) {
	noDuration := derivedScope()
	noDuration.Tables[0].Measures = []string{"fare_amount", "tip_amount", "trip_distance"}
	noAmount := derivedScope()
	noAmount.Tables[0].Amount = ""
	cases := []struct {
		name  string
		scope *Scope
		plan  Plan
		want  string
	}{
		{"unknown id", derivedScope(), hourPlan(Measure{Name: "x", Measure: "derived:tip_per_mile"}), "is not one of"},
		{"no duration sum", noDuration, hourPlan(Measure{Name: "speed", Measure: "derived:speed_mph"}), "keeps no sums"},
		{"no amount column", noAmount, hourPlan(Measure{Name: "fpm", Measure: "derived:fare_per_mile"}), "keeps no sums"},
		{"share faking fare per mile", derivedScope(), hourPlan(Measure{Name: "fpm", Measure: "share:sum:fare_amount/sum:trip_distance"}), "derived:fare_per_mile"},
		{"share faking speed", derivedScope(), hourPlan(Measure{Name: "v", Measure: "share:sum:trip_distance/sum:_duration"}), "derived:speed_mph"},
		{"share of two units", derivedScope(), hourPlan(Measure{Name: "v", Measure: "share:sum:tip_amount/sum:trip_distance"}), "one unit"},
		{"derived on a base table", derivedScope(), Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "v", Measure: "derived:speed_mph"}}, Limit: 1}, "not one of"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Check(c.scope, c.plan)
			var r *Refusal
			if !errors.As(err, &r) || !strings.Contains(r.Reason, c.want) {
				t.Fatalf("want a refusal with %q, got %v", c.want, err)
			}
		})
	}
}

func TestATipShareOfTheFareStaysAShare(t *testing.T) {
	if _, err := Check(derivedScope(), hourPlan(Measure{Name: "tip_share", Measure: "share:sum:tip_amount/sum:fare_amount"})); err != nil {
		t.Fatal(err)
	}
}

func TestDerivedMeasuresRenderBothSumsAndCodeDivides(t *testing.T) {
	c, err := Check(derivedScope(), hourPlan(Measure{Name: "rides", Measure: "rows"}, Measure{Name: "speed", Measure: "derived:speed_mph"},
		Measure{Name: "fpm", Measure: "derived:fare_per_minute"}))
	if err != nil {
		t.Fatal(err)
	}
	c.Plan.Order = []Order{{Column: "speed", Desc: true}}
	q := Render(&c)
	for _, want := range []string{`element_at(c.sums, 'trip_distance')`, `"speed__a"`, `"speed__b"`, `"fpm__b"`, `3600 * CAST(`} {
		if !strings.Contains(q.SQL, want) {
			t.Fatalf("SQL lacks %s:\n%s", want, q.SQL)
		}
	}
	rows := [][]string{
		{"9", "100", "10.5", "3600", "180", "13333.33", "100"},
		{"5", "40", "25", "3600", "80.4", "3600", "40"},
		{"3", "0", "0", "0", "0", "0", "0"},
		{"4", "50", "0", "0", "0", "0", "50"},
	}
	gs := ReadRows(&c, rows)
	if math.Abs(gs[0].Values["speed"]-10.5) > 1e-9 || math.Abs(gs[1].Values["speed"]-25.0) > 1e-9 {
		t.Fatalf("mph %v %v, want the story's 10.5 and 25.0", gs[0].Values["speed"], gs[1].Values["speed"])
	}
	if math.Abs(gs[1].Values["fpm"]-1.34) > 1e-9 {
		t.Fatalf("fare per minute %v", gs[1].Values["fpm"])
	}
	if len(gs) != 3 || gs[2].Keys[0] != "4" {
		t.Fatalf("zero rows kept a group: %+v", gs)
	}
	if _, ok := gs[2].Values["speed"]; ok {
		t.Fatalf("zero distance and duration gave a value: %v", gs[2].Values)
	}
	if got := c.valuePhrase(c.Plan.Measures[1], 10.5); got != "10.50 mph" {
		t.Fatalf("phrase %q", got)
	}
}

func TestThePlanPromptNamesTheDerivedIDs(t *testing.T) {
	p := PlanPrompt("how fast are rides at 9", derivedScope(), nil, nil, "")
	if !strings.Contains(p, `"derived":["fare_per_mile","fare_per_minute","speed_mph"]`) || !strings.Contains(planSystem, "derived:<id>") {
		t.Fatal("the prompt does not list the derived ids")
	}
}
