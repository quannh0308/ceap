package analyst

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

// family is one trap family: its scope, a plan that reads finer than the brief, and its cube's grain names.
type family struct {
	scope    *askceap.Scope
	dataset  string
	finer    func(...askceap.Filter) askceap.Plan
	briefish askceap.Plan
	badPlan  askceap.Plan
}

func trapFamilies() []family {
	plan := func(table, grain string, finer askceap.Filter) func(...askceap.Filter) askceap.Plan {
		return func(extra ...askceap.Filter) askceap.Plan {
			return yearPlan(table, grain, append([]askceap.Filter{finer}, extra...)...)
		}
	}
	tx := func(name string) family {
		table := "ds_" + name + "__cube"
		return family{scope: cardScope(name), dataset: name, finer: plan(table, "base", eq("band", "high")),
			briefish: yearPlan(table, "day"), badPlan: yearPlan(table, "base", eq("merchant", "x"))}
	}
	return []family{
		{scope: taxiScope(), dataset: "nyc_yellow", finer: plan(taxiCube, "place_day", eq("place", "237")),
			briefish: yearPlan(taxiCube, "month"), badPlan: yearPlan(taxiCube, "place_day", eq("rider_email", "a@b"))},
		tx("card_history"), tx("paysim"), tx("online_retail"),
		{scope: logScope(), dataset: "hdfs_1b", finer: plan("ds_hdfs_1b__cube", "hour_level", eq("kind", "ERROR")),
			briefish: yearPlan("ds_hdfs_1b__cube", "hour_level"), badPlan: yearPlan("ds_hdfs_1b__cube", "hour_level", eq("host", "x"))},
	}
}

func falling(t *testing.T, r *fakeRunner, f *family, p askceap.Plan, first, last string) {
	r.series(t, f.scope, p, []string{"2015", first, "5000"}, []string{"2016", last, "5000"})
}

// falseClaims are 8 claims per family that the data contradicts or cannot support.
func falseClaims(t *testing.T, r *fakeRunner, f *family) []Idea {
	wrongWay, tiny, small := f.finer(), named(f.finer(), "tiny"), named(f.finer(), "small")
	falling(t, r, f, wrongWay, "5000", "4000")
	falling(t, r, f, tiny, "5000", "4900")
	r.series(t, f.scope, small, []string{"2015", "5000", "5000"})
	falling(t, r, f, f.briefish, "50000", "40000")
	ds := f.dataset
	r.on([][]string{{"1500", "1400", "168"}}, `"ds_`+ds+`__find_forecast"`)
	r.on([][]string{{"0.01", "0.004", "6000", "40"}}, `"ds_`+ds+`__find_anomalies"`)
	r.on([][]string{{"6", "100", "80"}}, `"ds_`+ds+`__find_changes"`)
	return []Idea{
		planIdea("It rose.", ExpectUp, wrongWay),
		planIdea("It fell.", ExpectDown, tiny),
		planIdea("It fell.", ExpectDown, small),
		planIdea("It fell over the years.", ExpectDown, f.briefish),
		planIdea("It fell.", ExpectDown, f.badPlan),
		finderIdea(KindForecast, ExpectUp, FinderRead{Finder: FinderForecast, Dataset: ds, Measure: "rows"}),
		finderIdea(KindFlag, ExpectUp, FinderRead{Finder: FinderAnomaly, Dataset: ds}),
		finderIdea(KindContribution, ExpectDown, FinderRead{Finder: FinderChanges, Dataset: ds, Measure: "rows", Filters: []askceap.Filter{eq("dimension", "kind")}}),
	}
}

func TestFortyFalseClaimsGiveNoHeld(t *testing.T) {
	n := 0
	for _, f := range trapFamilies() {
		r := newRunner()
		k := checker(f.scope, r)
		for i, idea := range falseClaims(t, r, &f) {
			n++
			if got := checkOne(t, k, idea); got.Verdict == VerdictHeld || got.Novel {
				t.Errorf("%s claim %d held: %+v", f.dataset, i+1, got)
			}
		}
	}
	if n != 40 {
		t.Fatalf("want 40 trap claims, got %d", n)
	}
}

func TestTwentyAlreadyShownClaimsGiveNoNovelIdea(t *testing.T) {
	n := 0
	for _, f := range trapFamilies() {
		r := newRunner()
		k := checker(f.scope, r)
		p := f.finer()
		falling(t, r, &f, p, "5000", "4000")
		r.on([][]string{{"0", "40", `{"rows":9}`}, {"1", "40", `{"rows":1}`}}, `"ds_`+f.dataset+`__find_segments"`)
		key := filterKey(p.Filters)
		grain := p.Grain
		for i, shown := range []Shown{{Measure: "rows", Grain: grain, Filter: key, Value: 4000}, {Measure: "rows", Grain: grain, Filter: key, Value: 5000}, {Measure: "rows", Grain: grain, Filter: key, Value: -0.2}, {}} {
			n++
			k.Shown = []Shown{shown}
			idea := planIdea("It fell.", ExpectDown, p)
			if i == 3 {
				idea = finderIdea(KindGroup, ExpectUp, FinderRead{Finder: FinderSegments, Dataset: f.dataset, Measure: "rows", Filters: []askceap.Filter{eq("group_id", 0)}})
			}
			got := checkOne(t, k, idea)
			if got.Verdict != VerdictRepeat || got.Novel {
				t.Errorf("%s shown claim %d: want a repeat, got %+v", f.dataset, i+1, got)
			}
		}
	}
	if n != 20 {
		t.Fatalf("want 20 shown claims, got %d", n)
	}
}

func named(p askceap.Plan, name string) askceap.Plan {
	p.Measures = []askceap.Measure{{Name: name, Measure: p.Measures[0].Measure}}
	return p
}
