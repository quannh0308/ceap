package cube

import (
	"fmt"
	"math"
	"math/rand/v2"
	"strings"
	"testing"
)

// syntheticWeeks are n zones over weeks Mondays from 2016-01-04: zone i has 1,000 + 100 i rides per weekday, its speed
// falls with its volume, and each week adds noise of sd pct percent.
func syntheticWeeks(n, weeks int, pct float64, seed uint64) weekly {
	r := rand.New(rand.NewPCG(seed, 7))
	w := weekly{zones: map[string]map[string]zoneWeek{}, days: map[string]int{}}
	for k := range weeks {
		wk := addDays("2016-01-04", 7*k)
		w.weeks = append(w.weeks, wk)
		w.days[wk] = 5
		for i := 1; i <= n; i++ {
			z := fmt.Sprint(i)
			if w.zones[z] == nil {
				w.zones[z] = map[string]zoneWeek{}
			}
			rides := (1000 + 100*float64(i)) * (1 + pct/100*r.NormFloat64())
			w.zones[z][wk] = zoneWeek{rides: rides, dist: rides * 2, dur: rides * 2 * 3600 / (20 - 0.3*float64(i)), days: 5}
		}
	}
	return w
}

func TestGuidancePairsNeverTouchAndStayFixedForTheSeed(t *testing.T) {
	w := syntheticWeeks(30, 20, 2, 1)
	touching := touchSet([][2]string{{"30", "29"}, {"28", "27"}, {"1", "2"}})
	pairs := MatchPairs(w, w.weeks, touching, "nyc/2", GuidanceZones)
	if len(pairs) != 14 {
		t.Fatalf("got %d pairs from 30 zones; zones 1 and 2 touch and are the last two left", len(pairs))
	}
	treatedFirst, seen := 0, map[string]bool{}
	for _, p := range pairs {
		if touching[pairKey(p.Treated, p.Held)] || seen[p.Treated] || seen[p.Held] || p.Treated == p.Held {
			t.Fatalf("pair %+v touches or repeats a zone", p)
		}
		seen[p.Treated], seen[p.Held] = true, true
		if p.Rides > p.HeldRides {
			treatedFirst++
		}
	}
	if treatedFirst == 0 || treatedFirst == len(pairs) {
		t.Fatalf("the coin always held out the same side: %d of %d", treatedFirst, len(pairs))
	}
	again := MatchPairs(w, w.weeks, touching, "nyc/2", GuidanceZones)
	for i := range pairs {
		if pairs[i] != again[i] {
			t.Fatalf("pairs moved for the same seed: %+v %+v", pairs[i], again[i])
		}
	}
}

func TestThePowerCheckRefusesATestTooSmallToSeeAndSaysHowLongItNeeds(t *testing.T) {
	w := syntheticWeeks(30, 20, 15, 2)
	pairs := MatchPairs(w, w.weeks[:12], nil, "s", GuidanceZones)
	diffs := weekDiffs(w, pairs, w.weeks[:12], w.weeks[12:])
	pw := PowerCheck(diffs, 5, 4)
	if pw.Pairs != 15 || pw.Weeks != 8 || pw.MDEPct <= 5 || pw.Passed {
		t.Fatalf("noisy zones %+v", pw)
	}
	if pw.NeedWeeks <= 4 || pw.mde(pw.NeedWeeks) > 5 || pw.mde(pw.NeedWeeks-1) <= 5 {
		t.Fatalf("need weeks %d: mde %.2f, one week less %.2f", pw.NeedWeeks, pw.mde(pw.NeedWeeks), pw.mde(pw.NeedWeeks-1))
	}
	quiet := PowerCheck(weekDiffs(syntheticWeeks(30, 20, 1, 3), pairs, w.weeks[:12], w.weeks[12:]), 5, 4)
	if !quiet.Passed || quiet.MDEPct >= 5 || quiet.NeedWeeks != 4 {
		t.Fatalf("quiet zones %+v", quiet)
	}
	if few := PowerCheck(diffs[:3], 5, 4); few.Passed || !strings.Contains(few.Text, "needs 4") {
		t.Fatalf("three pairs %+v", few)
	}
}

func TestATestReadIsTheMeanPerPairDifferenceWithAnIntervalOverPairs(t *testing.T) {
	diffs := [][]float64{{1, 3}, {2, 4}, {3, 5}, {4, 6}}
	r := ReadTest(diffs, "test", StrengthProven)
	if r.Pairs != 4 || r.EffectPct != 3.5 || r.LowPct >= 3.5 || r.HighPct <= 3.5 || r.Stopped {
		t.Fatalf("read %+v", r)
	}
	h := tQuantile(z975, 3) * sdOf([]float64{2, 3, 4, 5}) / 2
	if math.Abs(r.HighPct-round(3.5+h, 1)) > 1e-9 {
		t.Fatalf("interval %v to %v, want half-width %.3f", r.LowPct, r.HighPct, h)
	}
	if math.Abs(tQuantile(z975, 10)-2.228) > 0.005 || math.Abs(tQuantile(z975, 30)-2.042) > 0.002 {
		t.Fatalf("t quantiles %.4f %.4f", tQuantile(z975, 10), tQuantile(z975, 30))
	}
	down := ReadTest([][]float64{{-5, 1}, {-6, 1}, {-4, 1}, {-5, 1}}, "test", "")
	if !down.Stopped || down.HalfHigh >= 0 {
		t.Fatalf("a test whose half-way upper bound is below zero goes on: %+v", down)
	}
}

func TestAStartedTestReadsOnlyRowsDatedInsideItsWindow(t *testing.T) {
	w := syntheticWeeks(30, 20, 1, 4)
	gd := Guidance{Pairs: MatchPairs(w, w.weeks[:12], nil, "s", GuidanceZones)}
	if r := ReadGuidanceTest(w, gd, "2016-06-06"); r.Text != NoNewData || r.Strength == StrengthProven {
		t.Fatalf("no week in the window %+v", r)
	}
	start := w.weeks[18]
	r := ReadGuidanceTest(w, gd, start)
	if r.Weeks != 2 || r.Strength == StrengthProven || r.From != start {
		t.Fatalf("two of four weeks in %+v", r)
	}
	more := syntheticWeeks(30, 24, 1, 4)
	if r := ReadGuidanceTest(more, gd, start); r.Weeks != 4 || r.Strength != StrengthProven {
		t.Fatalf("the full duration %+v", r)
	}
}

func TestAReplayIsNeverProvenByTestAndTheRevenueGoalWarns(t *testing.T) {
	w := syntheticWeeks(30, 26, 2, 5)
	r := replay(w, nil, "s", "2016-01-01", "2016-05-31", "2016-06-01", "2016-06-30")
	if r == nil || r.Label != ReplayLabel || r.Strength == StrengthProven || r.Pairs != 15 || r.Weeks != 4 || !strings.HasPrefix(r.Text, "Replay, not a test") {
		t.Fatalf("replay %+v", r)
	}
	if goalConflict("more rides per hour") != "" || !strings.Contains(goalConflict("more fare revenue"), "may lower revenue") {
		t.Fatal("goal conflict")
	}
}

func TestGuidanceLeavesOutTheWeeksThatHoldAHoliday(t *testing.T) {
	weeks := []string{"2016-11-14", "2016-11-21", "2016-11-28", "2016-12-19", "2016-12-26"}
	got := withoutHolidayWeeks(weeks, []Holiday{{"2016-11-24", "Thanksgiving Day"}, {"2016-12-26", "Christmas Day"}})
	if strings.Join(got, ",") != "2016-11-14,2016-11-28,2016-12-19" {
		t.Fatalf("weeks %v", got)
	}
}

func TestANegativeNumberUnderOneKeepsItsSign(t *testing.T) {
	if fmtN(-0.7, 1) != "-0.7" || signed(-0.2) != "-0.2%" || fmtN(-1234.5, 1) != "-1,234.5" || signedPts(-0.7) != "-0.7" {
		t.Fatalf("%s %s %s %s", fmtN(-0.7, 1), signed(-0.2), fmtN(-1234.5, 1), signedPts(-0.7))
	}
}

func TestGuidancePairsCarryTheirZoneNames(t *testing.T) {
	g := grammar{names: map[string]zone{"161": {name: "Midtown Center", borough: "Manhattan"}}}
	pairs := []GuidancePair{{Treated: "161", Held: "999"}}
	g.namePairs(pairs)
	if pairs[0].TreatedName != "Midtown Center" || pairs[0].HeldName != "" {
		t.Fatalf("pairs %+v", pairs)
	}
}
