package analyst

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const taxiCube = "ds_nyc_yellow__cube"

func zonePlan() askceap.Plan {
	return yearPlan(taxiCube, "place_day", eq("place", "237"), eq("day_type", "weekday"), from("day", "2015-07-01"))
}

func checkOne(t *testing.T, k *Checker, idea Idea) Result {
	t.Helper()
	r, err := k.CheckIdea(context.Background(), "h1", "us.anthropic.claude-sonnet-4-6", idea)
	if err != nil {
		t.Fatalf("CheckIdea: %v", err)
	}
	return r
}

func planIdea(claim, expect string, p askceap.Plan) Idea {
	return Idea{Claim: claim, Kind: KindTrend, Checks: []Check{{Plan: &p, Expect: expect}}}
}

func TestAPlanThatFallsAfterTheCutHolds(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	r.series(t, k.Scope, zonePlan(), []string{"2015", "1000", "1000"}, []string{"2016", "880", "880"})
	got := checkOne(t, k, planIdea("Weekday rides in zone 237 fell after mid-2015.", ExpectDown, zonePlan()))
	if got.Verdict != VerdictHeld || !got.Novel || got.Effect > -0.119 || got.MinEffect != DefaultMinEffect {
		t.Fatalf("want a novel held idea at -12%%, got %+v", got)
	}
	if !strings.Contains(got.Text, "went from 1,000 for 2015 to 880 for 2016 (-12.0%)") {
		t.Fatalf("the sentence misses the check's numbers: %q", got.Text)
	}
	if !strings.HasPrefix(got.Text, "Weekday rides in zone 237") {
		t.Fatalf("a grounded claim with no cause word leads the sentence: %q", got.Text)
	}
}

func TestAPlanWithNoLimitGetsTheLargestOne(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	p := zonePlan()
	p.Limit = askceap.MaxLimit
	r.series(t, k.Scope, p, []string{"2015", "1000", "1000"}, []string{"2016", "880", "880"})
	p.Limit = 0
	if got := checkOne(t, k, planIdea("Weekday rides in zone 237 fell after mid-2015.", ExpectDown, p)); got.Verdict != VerdictHeld {
		t.Fatalf("a plan with no limit should run, got %+v", got)
	}
}

func TestABriefOnlyPlanIsReadFromTheCutOn(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	r.series(t, k.Scope, yearPlan(taxiCube, "month", askceap.Filter{Column: "month", Op: ">=", Value: "2015-07"}),
		[]string{"2015", "1000", "1000"}, []string{"2016", "880", "880"})
	if got := checkOne(t, k, planIdea("Rides fell.", ExpectDown, yearPlan(taxiCube, "month"))); got.Verdict != VerdictHeld {
		t.Fatalf("a brief-only plan should be judged on the months after the cut, got %+v", got)
	}
}

func TestVerdictsFromDirectionEffectAndRows(t *testing.T) {
	cases := []struct {
		name, expect, verdict string
		rows                  [][]string
		bands                 map[string]cube.Band
	}{
		{"wrong direction", ExpectUp, VerdictDidNotHold, [][]string{{"2015", "1000", "1000"}, {"2016", "880", "880"}}, nil},
		{"under 5%", ExpectDown, VerdictDidNotHold, [][]string{{"2015", "1000", "1000"}, {"2016", "970", "970"}}, nil},
		{"inside the band", ExpectDown, VerdictDidNotHold, [][]string{{"2015", "1000", "1000"}, {"2016", "880", "880"}}, map[string]cube.Band{"rows": {LowPct: -15, HighPct: 9}}},
		{"one side small", ExpectDown, VerdictCannotCheck, [][]string{{"2015", "1000", "19"}, {"2016", "880", "880"}}, nil},
		{"one group", ExpectDown, VerdictCannotCheck, [][]string{{"2015", "1000", "1000"}}, nil},
		{"not a number", ExpectDown, VerdictCannotCheck, [][]string{{"2015", "x", "1000"}, {"2016", "880", "880"}}, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newRunner()
			k := checker(taxiScope(), r)
			k.Bands = c.bands
			r.series(t, k.Scope, zonePlan(), c.rows...)
			claim := map[string]string{ExpectUp: "Rides rose.", ExpectDown: "Rides fell."}[c.expect]
			if got := checkOne(t, k, planIdea(claim, c.expect, zonePlan())); got.Verdict != c.verdict || got.Novel {
				t.Fatalf("want %s, got %+v", c.verdict, got)
			}
		})
	}
}

func TestPlansTheCheckerCannotRun(t *testing.T) {
	cases := map[string]askceap.Plan{
		"before cut":  yearPlan(taxiCube, "day", from("day", "2014-01-01")),
		"refused":     yearPlan("ds_other__cube", "month"),
		"no time":     {Table: taxiCube, Grain: "place_day", Measures: []askceap.Measure{{Name: "rides", Measure: "rows"}}, Groups: []string{"place"}, Limit: 10},
		"quantile":    {Table: taxiCube, Grain: "month", Measures: []askceap.Measure{{Name: "q", Measure: "quantile:fare_amount:0.5"}}, Groups: []string{"year"}, Limit: 10},
		"heavy table": {Table: "ds_nyc_yellow", Measures: []askceap.Measure{{Name: "rides", Measure: "count"}}, Groups: []string{"year:pickup_datetime"}, Filters: []askceap.Filter{{Column: "fare_amount", Op: ">", Value: 10.0}}, Limit: 10},
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			k := checker(taxiScope(), newRunner())
			if got := checkOne(t, k, planIdea("Rides fell.", ExpectDown, p)); got.Verdict != VerdictCannotCheck || got.Reason == "" {
				t.Fatalf("want cannot check with a reason, got %+v", got)
			}
		})
	}
}

func TestAgainstCityComparesWithAllPlaces(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	p := zonePlan()
	r.series(t, k.Scope, p, []string{"2015", "1000", "1000"}, []string{"2016", "800", "800"})
	city := yearPlan(taxiCube, "place_day", eq("day_type", "weekday"), from("day", "2015-07-01"))
	r.series(t, k.Scope, city, []string{"2015", "100000", "100000"}, []string{"2016", "95000", "95000"})
	idea := Idea{Claim: "Zone 237 fell faster than the city.", Kind: KindCompare, Checks: []Check{{Plan: &p, Expect: ExpectDown, Against: AgainstCity}}}
	got := checkOne(t, k, idea)
	if got.Verdict != VerdictHeld || got.Effect > -0.149 || !strings.Contains(got.Text, "against -5.0% for all places") {
		t.Fatalf("want held at -15 points against the city, got %+v", got)
	}
	r.series(t, k.Scope, city, []string{"2015", "100000", "100000"}, []string{"2016", "78000", "78000"})
	if got := checkOne(t, k, idea); got.Verdict != VerdictDidNotHold {
		t.Fatalf("a zone that fell less than the city does not hold, got %+v", got)
	}
	noPlace := yearPlan(taxiCube, "place_day", eq("day_type", "weekday"))
	idea.Checks[0].Plan = &noPlace
	if got := checkOne(t, k, idea); got.Verdict != VerdictCannotCheck {
		t.Fatalf("against city needs a place filter, got %+v", got)
	}
}

func TestARepeatOfAShownNumberIsNotNovel(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	r.series(t, k.Scope, zonePlan(), []string{"2015", "1000", "1000"}, []string{"2016", "880", "880"})
	k.Shown = []Shown{{Measure: "rows", Grain: "place_day", Filter: filterKey(zonePlan().Filters), Value: 880}}
	if got := checkOne(t, k, planIdea("Rides fell.", ExpectDown, zonePlan())); got.Verdict != VerdictRepeat || got.Novel {
		t.Fatalf("want a repeat, got %+v", got)
	}
}

func TestCauseWordsAndWrongNumbersKeepTheTemplate(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	r.series(t, k.Scope, zonePlan(), []string{"2015", "1000", "1000"}, []string{"2016", "880", "880"})
	for _, claim := range []string{"Rides fell because for-hire cars grew.", "Rides fell by 30% in zone 237."} {
		got := checkOne(t, k, planIdea(claim, ExpectDown, zonePlan()))
		if got.Verdict != VerdictHeld || !strings.HasPrefix(got.Text, "Rides where day type is weekday and place is 237 went from 1,000") {
			t.Fatalf("%q: want the template sentence only, got %q", claim, got.Text)
		}
	}
}

func TestShareMeasureDividesItsTwoColumns(t *testing.T) {
	r := newRunner()
	k := checker(cardScope("card_history"), r)
	p := askceap.Plan{Table: "ds_card_history__cube", Grain: "base", Measures: []askceap.Measure{{Name: "fraud", Measure: "share:outcome/rows"}},
		Groups: []string{"year"}, Filters: []askceap.Filter{eq("band", "high")}, Limit: 10}
	r.series(t, k.Scope, p, []string{"2015", "4", "1000", "1000"}, []string{"2016", "8", "1000", "1000"})
	got := checkOne(t, k, Idea{Claim: "The fraud share rose.", Kind: KindShare, Checks: []Check{{Plan: &p, Expect: ExpectUp}}})
	if got.Verdict != VerdictHeld || got.Effect < 0.99 {
		t.Fatalf("want the share to double, got %+v", got)
	}
}

func TestCostAndQueryFailures(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	k.Budget = &fakeBudget{refuse: errors.New("over the monthly cap")}
	if got := checkOne(t, k, planIdea("Rides fell.", ExpectDown, zonePlan())); got.Verdict != VerdictCannotCheck || !strings.Contains(got.Reason, "cost check") {
		t.Fatalf("a refused reservation cannot be checked, got %+v", got)
	}
	k.Budget = &fakeBudget{}
	if got := checkOne(t, k, planIdea("Rides fell.", ExpectDown, zonePlan())); got.Verdict != VerdictCannotCheck || !strings.Contains(got.Reason, "no output for this data") {
		t.Fatalf("a failed query cannot be checked, got %+v", got)
	}
	r.pending = true
	if got := checkOne(t, k, planIdea("Rides fell.", ExpectDown, zonePlan())); got.Verdict != VerdictCannotCheck || !strings.Contains(got.Reason, "longer than") {
		t.Fatalf("a query past the wait cannot be checked, got %+v", got)
	}
	r.fail = errors.New("throttled")
	p := zonePlan()
	if _, err := k.CheckIdea(context.Background(), "h1", "m", planIdea("x", ExpectDown, p)); err == nil {
		t.Fatal("a query that cannot start is an error, not a verdict")
	}
}

func TestCuratedAnswers(t *testing.T) {
	k := checker(taxiScope(), newRunner())
	idea := Idea{Claim: "For-hire pickups rose.", Kind: KindCurated, Checks: []Check{{Curated: "yellow_vs_fhv", Expect: ExpectUp}}}
	if got := checkOne(t, k, idea); got.Verdict != VerdictCannotCheck {
		t.Fatalf("no curated reader means cannot check, got %+v", got)
	}
	k.Curated = fakeCurated{"yellow_vs_fhv": {Measure: "fhv_rides", Grain: "year", Words: "for-hire pickups", FirstAt: "2015", LastAt: "2016",
		First: 63388532, Last: 132114083, FirstRows: 63388532, LastRows: 132114083}}
	if got := checkOne(t, k, idea); got.Verdict != VerdictHeld || !strings.Contains(got.Text, "+108.4%") {
		t.Fatalf("want held at +108.4%%, got %+v", got)
	}
	idea.Checks[0].Curated = "unknown"
	if got := checkOne(t, k, idea); got.Verdict != VerdictCannotCheck {
		t.Fatalf("an unknown curated answer cannot be checked, got %+v", got)
	}
}

func TestTwoPlanCompareJudgesTheDifferenceOfChanges(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	night := yearPlan(taxiCube, "place_day", eq("extra", "night"), from("day", "2015-07-01"))
	day := yearPlan(taxiCube, "place_day", eq("extra", "day"), from("day", "2015-07-01"))
	r.series(t, k.Scope, night, []string{"2015", "1000", "1000"}, []string{"2016", "950", "950"})
	r.series(t, k.Scope, day, []string{"2015", "2000", "2000"}, []string{"2016", "1600", "1600"})
	idea := Idea{Claim: "Night rides fell less than day rides.", Kind: KindCompare, Checks: []Check{{Plan: &night, Expect: ExpectUp}, {Plan: &day, Expect: ExpectDown}}}
	got := checkOne(t, k, idea)
	if got.Verdict != VerdictHeld || got.Effect < 0.149 || !strings.Contains(got.Text, "against -20.0% for rides") {
		t.Fatalf("want held at +15 points against day rides, got %+v", got)
	}
	idea.Checks[0].Expect = ExpectDown
	if got := checkOne(t, k, idea); got.Verdict != VerdictDidNotHold {
		t.Fatalf("want did not hold, got %+v", got)
	}
}

func TestAFindingReadsMeasureNamesAsWordsAndSharesAsPercents(t *testing.T) {
	if got := measureWords("Avg_fpm"); got != "mean fare per mile" {
		t.Fatalf("measure words %q", got)
	}
	share := Outcome{Measure: "share:fhv", Words: "for-hire share", First: 0.303, Last: 0.502}
	count := Outcome{Measure: "sum:rows", Words: "ride_count", First: 13342951, Last: 10446697}
	if shown(&share, share.First) != "30.3%" || shown(&count, count.First) != "13,342,951" || shown(&count, 5.548) != "5.548" {
		t.Fatalf("shown %q %q %q", shown(&share, share.First), shown(&count, count.First), shown(&count, 5.548))
	}
}

func TestACompareOnTwoWindowsCannotBeChecked(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	night := yearPlan(taxiCube, "place_day", eq("extra", "night"), from("day", "2015-07-01"))
	day := yearPlan(taxiCube, "place_day", eq("extra", "day"), from("day", "2015-07-01"))
	r.series(t, k.Scope, night, []string{"2015", "1000", "1000"}, []string{"2016", "950", "950"})
	r.series(t, k.Scope, day, []string{"2014", "2000", "2000"}, []string{"2016", "1600", "1600"})
	idea := Idea{Claim: "Night rides fell less than day rides.", Kind: KindCompare, Checks: []Check{{Plan: &night, Expect: ExpectUp}, {Plan: &day, Expect: ExpectDown}}}
	if got := checkOne(t, k, idea); got.Verdict != VerdictCannotCheck || !strings.Contains(got.Reason, "different times") {
		t.Fatalf("two windows should not compare, got %+v", got)
	}
	if !claimsRate("The share of big payments rises", []Outcome{{Measure: "rows"}}) || claimsRate("The share rises", []Outcome{{Measure: "share:x", First: 0.1, Last: 0.2}}) {
		t.Fatal("a share claim on a row count should not lead the sentence")
	}
}

func TestTheCutReadsAsTheFirstMonthTheCheckRead(t *testing.T) {
	if got := cutWords.ReplaceAllString("Mean amount rises after the cut", "from 1993-01"); got != "Mean amount rises from 1993-01" {
		t.Fatalf("cut words %q", got)
	}
}
