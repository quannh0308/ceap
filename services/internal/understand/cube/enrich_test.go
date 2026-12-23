package cube

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

// weatherDays are two weekday months of the cube's day grain with their weather: dry weekdays at 100,000 rides and
// 12 mph, rain weekdays at 110,000 rides and 10.8 mph, snow weekdays at 70,000 rides and 9 mph.
func weatherDays() []readout.Row {
	var out []readout.Row
	for _, month := range []string{"2014-01", "2014-02"} {
		for d := 1; d <= 20; d++ {
			rides, miles, prcp, snow := 100_000.0, 200_000.0, "0", "0"
			switch {
			case d <= 3:
				rides, miles, prcp = 110_000, 198_000, "12.5"
			case d <= 6:
				rides, miles, prcp, snow = 70_000, 105_000, "4", "40"
			}
			out = append(out, readout.Row{fmt.Sprintf("%s-%02d", month, d), "weekday", fmt.Sprint(rides), fmt.Sprint(rides), fmt.Sprint(miles), fmt.Sprint(rides * 600), prcp, snow})
		}
		out = append(out, readout.Row{month + "-25", "weekend", "50000", "50000", "100000", "3e7", "30", "0"})
	}
	return out
}

func enrichedCube(t *testing.T) *fakeCube {
	c := engineCube(t)
	var hire []readout.Row
	for z := range 20 {
		hire = append(hire, readout.Row{fmt.Sprint(100 + z), fmt.Sprint(300_000 - z*1000), fmt.Sprint(100_000 - z*1000)})
	}
	hire = append(hire, readout.Row{"", "0", "500000"})
	extra := []answer{
		{[]string{"WITH w AS", "grain = 'day'"}, weatherDays()},
		{[]string{"max(zone) AS zone"}, []readout.Row{{"100", "Penn Station/Madison Sq West", "Manhattan"}, {"101", "Upper East Side South", "Manhattan"}, {"102", "JFK Airport", "Queens"}}},
		{[]string{"max(borough) AS borough", "grain = 'place_band'"}, []readout.Row{{"Manhattan", "day", "900000", "900000", "1800000", "6.48e8"}, {"Manhattan", "night", "100000", "100000", "300000", "6e7"},
			{"Queens", "day", "100000", "100000", "500000", "1.2e8"}}},
		{[]string{"WITH f AS", "month BETWEEN '2015-01' AND '2016-12'"}, hire},
	}
	c.answers = append(extra, c.answers...)
	return c
}

func askEnriched(t *testing.T, enriched map[string]Enriched, models []Model) Questions {
	t.Helper()
	qs, err := Engine(context.Background(), enrichedCube(t), Ask{Plan: enginePlan(), State: State{Rows: 962_681_221, At: "x"}, Enriched: enriched, Models: models})
	if err != nil {
		t.Fatal(err)
	}
	checkAsked(t, qs)
	return qs
}

func loaded(ids ...string) map[string]Enriched {
	out := map[string]Enriched{}
	for _, id := range ids {
		s, _ := CandidateByID(id)
		e := Enriched{Source: s, Status: EnrichLoaded, Dataset: s.Dataset, Version: 1}
		if id == SourceNeighbours {
			e.Pairs, e.Zones = [][2]string{{"100", "101"}, {"102", "100"}}, 263
		}
		out[id] = e
	}
	return out
}

func proposal(qs Questions, id string) (Proposal, bool) {
	i := slices.IndexFunc(qs.Enrichments, func(p Proposal) bool { return p.Source.ID == id })
	if i < 0 {
		return Proposal{}, false
	}
	return qs.Enrichments[i], true
}

func TestAFamilyWithNoSourcesIsProposedOnlyTheSourcesARankedQuestionNeeds(t *testing.T) {
	qs := askEnriched(t, nil, nil)
	weather, ok := proposal(qs, SourceWeather)
	if !ok || weather.OverlapMonths != 72 || weather.OverlapFrom != "2011-01" || weather.OverlapTo != "2016-12" || weather.Status != EnrichProposed {
		t.Fatalf("weather proposal %+v", weather)
	}
	if u := weather.Unlocks[0]; u.QuestionID != "weather_rides" || u.From != NeedsEnrichment || u.To != ReadyNow || u.Rank == 0 {
		t.Fatalf("weather unlocks %+v", weather.Unlocks)
	}
	hire, ok := proposal(qs, SourceForHire)
	if !ok || hire.OverlapMonths != 24 || hire.OverlapFrom != "2015-01" || hire.OverlapTo != "2016-12" {
		t.Fatalf("for-hire proposal %+v", hire)
	}
	if n, ok := proposal(qs, SourceNeighbours); !ok || n.Unlocks[0].To != NeedsTest {
		t.Fatalf("neighbour proposal %+v", n)
	}
	if _, ok := proposal(qs, SourcePointZone); ok {
		t.Fatal("the copy holds zone ids, so no point-to-zone join is proposed")
	}
	if q := asked(t, qs, "for_hire_share"); q.Question.Readiness != NeedsEnrichment || !strings.Contains(q.Answer.Text, "2015-01 to 2016-12, 24 months") {
		t.Fatalf("for-hire question %+v", q)
	}
	if slices.ContainsFunc(qs.Cannot, func(c string) bool { return strings.Contains(c, "for-hire") }) {
		t.Fatalf("the for-hire line is a question now, not a cannot line: %v", qs.Cannot)
	}
	i := slices.IndexFunc(qs.Checks, func(c NeedCheck) bool { return c.Source == SourcePointZone })
	if i < 0 || qs.Checks[i].Needed || !strings.Contains(qs.Checks[i].Reason, "72 of 72 months") {
		t.Fatalf("checks %+v", qs.Checks)
	}
}

func TestLoadedWeatherAnswersTheWeatherQuestionAgainstDryDaysOfTheSameMonth(t *testing.T) {
	qs := askEnriched(t, loaded(SourceWeather), nil)
	w := asked(t, qs, "weather_rides")
	if w.Question.Readiness != ReadyNow || len(w.Answer.SQL) != 1 || !strings.Contains(w.Answer.SQL[0], "USW00094728") {
		t.Fatalf("weather %+v", w)
	}
	for _, want := range []string{"joins on 42 days", "On the 6 weekdays with 10 mm of rain or more, rides were +10.0% and trip speed -10.0%", "On the 6 weekdays with 25 mm of snow or more, rides were -30.0% and trip speed -25.0%"} {
		if !strings.Contains(w.Answer.Text, want) {
			t.Fatalf("weather answer %q lacks %q", w.Answer.Text, want)
		}
	}
	if p, ok := proposal(qs, SourceWeather); !ok || p.Status != EnrichLoaded || p.Unlocks[0].From != NeedsEnrichment {
		t.Fatalf("a loaded source keeps its card with what it unlocked: %+v", p)
	}
}

func TestLoadedZonesNameThePlacesAndAnswerByBorough(t *testing.T) {
	before := askEnriched(t, nil, nil)
	qs := askEnriched(t, loaded(SourceZones), nil)
	slow := asked(t, qs, "place_speed")
	if !strings.Contains(slow.Answer.Text, "Penn Station/Madison Sq West (Manhattan) at 8.0 mph") || strings.Contains(slow.Answer.Text, "zone 100") || slow.Answer.Text == asked(t, before, "place_speed").Answer.Text {
		t.Fatalf("named zones: %s", slow.Answer.Text)
	}
	if !strings.HasPrefix(slow.Question.Text, "Which zones ") || !strings.Contains(slow.Answer.Text, "Of the 20 zones with at least") {
		t.Fatalf("named question %q answer %q", slow.Question.Text, slow.Answer.Text)
	}
	b := asked(t, qs, "borough_rides")
	if b.Question.Readiness != ReadyNow || !strings.Contains(b.Answer.Text, "Manhattan 90.9%, Queens 9.1%") || !strings.Contains(b.Answer.Text, "slowest in Manhattan, at 10.0 mph") {
		t.Fatalf("borough %+v", b.Answer)
	}
}

func TestTheNeighbourTableTurnsTheGuidanceTestFromNeedsEnrichmentToNeedsATest(t *testing.T) {
	if g := asked(t, askEnriched(t, nil, nil), "guidance_test"); g.Question.Readiness != NeedsEnrichment {
		t.Fatalf("guidance without the table %+v", g.Question)
	}
	g := asked(t, askEnriched(t, loaded(SourceNeighbours), nil), "guidance_test")
	if g.Question.Readiness != NeedsTest || !strings.Contains(g.Answer.Text, "Of the 105 pairs of the 15 busiest zones, 103 do not touch") ||
		!strings.Contains(g.Question.Test.Size, "103 of 105 pairs") {
		t.Fatalf("guidance with the table %+v %+v", g.Answer.Text, g.Question.Test)
	}
}

func TestLoadedForHireTripsGiveTheShareByZoneInTheMonthsBothCover(t *testing.T) {
	f := asked(t, askEnriched(t, loaded(SourceForHire), nil), "for_hire_share")
	if f.Question.Readiness != ReadyNow || !strings.Contains(f.Answer.Text, "zone 100 25.0%") || !strings.Contains(f.Answer.Text, "of for-hire pickups name no zone") {
		t.Fatalf("for-hire %+v", f.Answer.Text)
	}
}

func TestASourceThatCoversNoMonthOfTheDataIsNotProposed(t *testing.T) {
	a := Asked{Question: Question{ID: "for_hire_share", Rank: 3, Readiness: NeedsEnrichment}}
	out, cannot := propose([]Asked{a}, map[string][]need{"for_hire_share": {{SourceForHire, ReadyNow}}}, nil, []string{"2013-01", "2014-12"}, ShapeTrip)
	if len(out) != 0 || len(cannot) != 1 || !strings.Contains(cannot[0], "no month of this data") {
		t.Fatalf("out %+v cannot %v", out, cannot)
	}
	if out, _ := propose([]Asked{{Question: Question{ID: "x", Readiness: ReadyNow}}}, map[string][]need{"x": {{SourceZones, ReadyNow}}}, nil, []string{"2013-01"}, ShapeTrip); len(out) != 0 {
		t.Fatal("a source that does not raise a question's readiness is not proposed")
	}
}

func TestASourceWithNoLicenseIsRefused(t *testing.T) {
	s, _ := CandidateByID(SourceWeather)
	if err := CheckSource(s); err != nil {
		t.Fatal(err)
	}
	for _, lic := range []string{"", "  ", "free to use", "http://example.com/terms"} {
		s.License = lic
		if err := CheckSource(s); err == nil {
			t.Fatalf("license %q passed", lic)
		}
	}
	s.License = ""
	if err := CheckSource(s); !errors.Is(err, ErrNoLicense) {
		t.Fatalf("err %v", err)
	}
	s.License, s.From, s.To = "https://www.nyc.gov/main/terms-of-use", "2016-12-31", "2011-01-01"
	if CheckSource(s) == nil {
		t.Fatal("a backwards range passed")
	}
	if err := WriteEnriched(context.Background(), nil, "f", Enriched{Source: Source{ID: "x1", Key: "date", Refresh: "none"}}, time.Now()); !errors.Is(err, ErrNoLicense) {
		t.Fatalf("a record with no license is never kept: %v", err)
	}
	for _, c := range Candidates(ShapeTrip) {
		if err := CheckSource(c); err != nil {
			t.Errorf("built-in %s: %v", c.ID, err)
		}
	}
}

func TestThePassingModelIsAskedOnTheModelRungWithItsAUCAndLimits(t *testing.T) {
	m := Model{Name: "taxi-tip", Predicts: "tip_amount >= 0.2 * fare_amount on the rows where payment_type = 1", Entity: "taxi ride", AUC: 0.5812, RuleAUC: 0.5346,
		TestRows: 105_097_379, Examples: 349_407_099, Positives: 200_000_000, Drivers: []string{"extra", "tolls amount"}}
	qs := askEnriched(t, nil, []Model{m})
	a := asked(t, qs, "model_taxi-tip")
	q := a.Question
	if q.Method != MethodModel || a.Answer.Strength != StrengthObserved || q.Readiness != ReadyNow {
		t.Fatalf("model question %+v", q)
	}
	for _, want := range []string{"58 of 100 pairs the right way round", "against 53 for the best one-column rule", "105,097,379 held-out taxi rides", "extra, tolls amount"} {
		if !strings.Contains(a.Answer.Text, want) {
			t.Fatalf("answer %q lacks %q", a.Answer.Text, want)
		}
	}
	if !slices.ContainsFunc(a.Answer.Limits, func(l string) bool { return strings.Contains(l, "use it for ranking only") }) {
		t.Fatalf("a weak model says so: %v", a.Answer.Limits)
	}
	if want := round(0.3*skill(0.5812)*supportOf(105_097_379), 3); q.Confidence != want || !strings.Contains(q.Why[1], "AUC 0.58") {
		t.Fatalf("confidence %v want %v: %s", q.Confidence, want, q.Why[1])
	}
	if math.Abs(q.Value-0.363) > 0.001 {
		t.Fatalf("value %v: the model covers 349,407,099 of 962,681,221 rides", q.Value)
	}
	if qs.Inputs == "" || !strings.Contains(qs.Inputs, "taxi-tip") {
		t.Fatalf("the run names the model it read: %q", qs.Inputs)
	}
}

func TestAModelWithNoHeldOutRowsIsNotAsked(t *testing.T) {
	qs := askEnriched(t, nil, []Model{{Name: "none", Predicts: "x", AUC: 0.9}})
	if slices.ContainsFunc(qs.Asked, func(a Asked) bool { return a.Question.Method == MethodModel }) {
		t.Fatal("a model with no test rows has no AUC to show")
	}
}

func TestAJoinThatFailsLeavesTheQuestionUnansweredAndSaysWhy(t *testing.T) {
	qs, err := Engine(context.Background(), engineCube(t), Ask{Plan: enginePlan(), State: State{Rows: 962_681_221, At: "x"}, Enriched: loaded(SourceWeather)})
	if err != nil {
		t.Fatal(err)
	}
	w := asked(t, qs, "weather_rides")
	if w.Question.Readiness != NeedsEnrichment || !slices.ContainsFunc(w.Answer.Limits, func(l string) bool { return strings.Contains(l, "join on the loaded source failed") }) {
		t.Fatalf("weather %+v", w)
	}
}

func TestARunReadBackShowsTheCurrentLoadState(t *testing.T) {
	qs := Questions{Enrichments: []Proposal{{Source: Source{ID: SourceWeather}, Status: EnrichFailed, Reason: "old"}}}
	RefreshLoads(&qs, map[string]Enriched{SourceWeather: {Status: EnrichLoaded, Version: 2, Rows: 466034}})
	if p := qs.Enrichments[0]; p.Status != EnrichLoaded || p.Reason != "" || p.Version != 2 || p.Rows != 466034 {
		t.Fatalf("%+v", p)
	}
}
