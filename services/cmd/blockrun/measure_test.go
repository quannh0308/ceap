package main

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func TestAListWithAKnownEffectGivesThatEffectInsideItsInterval(t *testing.T) {
	var treated, held []Unit
	success := map[string]bool{}
	for i := range 2000 {
		tk, hk := fmt.Sprintf("t%04d", i), fmt.Sprintf("h%04d", i)
		treated, held = append(treated, Unit{Key: tk, Arm: mr.ArmTreated}), append(held, Unit{Key: hk, Arm: mr.ArmHoldout})
		success[tk] = i%10 < 3
		success[hk] = i%10 < 2
	}
	effect, ci := PersonEffect(treated, held, success)
	if math.Abs(effect-0.10) > 1e-9 || ci[0] >= 0.10 || ci[1] <= 0.10 || ci[0] <= 0 {
		t.Fatalf("effect %.4f, interval %v; the list was built with 30%% against 20%%", effect, ci)
	}
}

func TestAPracticeZoneListWithBetterPicksShowsTheGainAndNoInterval(t *testing.T) {
	g := newRig(t)
	rec := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	g.live(t, rec, zonePairs)
	rows := forecastRows(10, 0)
	answer := forecastLake(rows)
	g.lake.answer = func(q string) ([][]string, error) {
		if !isQuery(q, "__cube") {
			return answer(q)
		}
		return cubeActuals(), nil
	}
	in := scoreRun(rec, "r-practice-measure", mr.ModePractice)
	in.Origin = "2016-12-31"
	res := g.drive(t, in)
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	m := g.output(t, res.carry[mr.BlockMeasure])
	q, ok := m.Data["pickQuality"].(float64)
	if !ok || m.Data["ci95"] != nil || m.Data["effect"] != nil || !strings.HasPrefix(m.Sentence, "Practice: how well it picks on past rows, nothing was sent") {
		t.Fatalf("practice measure %v: %s", m.Data, m.Sentence)
	}
	if q <= 0.2 {
		t.Fatalf("the forecast picked its busiest zone-hours, yet the gain over last week's pattern is %.3f", q)
	}
	run, err := g.store.GetRun(context.Background(), rec.RecipeID, mr.FlowScore, in.RunID)
	if m.Data["verdict"] != VerdictBeat || err != nil || run.Blocks[mr.BlockMeasure].Verdict != VerdictBeat {
		t.Fatalf("a busy pick with more rides than last week's beats it: %v %+v %v", m.Data["verdict"], run.Blocks[mr.BlockMeasure], err)
	}
	if measureVerdict(measureRead{quality: &q}, true) != VerdictLost {
		t.Fatal("a pick that wants the lowest units and got higher ones loses to its baseline")
	}
	e := 0.02
	if measureVerdict(measureRead{effect: &e, ci95: []float64{-0.01, 0.05}}, false) != "" || measureVerdict(measureRead{effect: &e, ci95: []float64{0.01, 0.05}}, false) != VerdictBeat {
		t.Fatal("an effect beats or loses only when its whole interval is on one side of zero")
	}
	lists, err := world.Send.Lists.Lists(context.Background(), rec.RecipeID)
	if err != nil || len(lists) != 1 || !lists[0].Practice || lists[0].Measure != m.Sentence {
		t.Fatalf("lists %+v %v", lists, err)
	}
}

// cubeActuals are flat rides the week before the origin and the forecast's own shape after it, so a pick that follows
// the forecast beats last week's pattern.
func cubeActuals() [][]string {
	var out [][]string
	for z := 1; z <= 10; z++ {
		for h := -7 * 24; h <= 7*24; h++ {
			at := origin.Add(time.Duration(h) * time.Hour)
			rides := 40.0
			if at.After(origin) {
				rides = float64(30+5*z) * (1 + math.Sin(float64(at.Hour())/24*2*math.Pi))
			}
			out = append(out, []string{fmt.Sprint(z), at.Format(time.DateOnly), fmt.Sprint(at.Hour()), fmt.Sprint(rides)})
		}
	}
	return out
}

func TestZonePickQualityAgainstTheBaselinesPicks(t *testing.T) {
	o := time.Date(2016, 6, 1, 23, 0, 0, 0, time.UTC)
	actual := map[string]float64{}
	for _, z := range []string{"1", "2"} {
		for h := 0; h < 24; h++ {
			actual[fmt.Sprintf("%s#2016-05-26#%d", z, h)] = map[string]float64{"1": 100, "2": 10}[z]
			actual[fmt.Sprintf("%s#2016-06-02#%d", z, h)] = map[string]float64{"1": 10, "2": 100}[z]
		}
	}
	picks := []Unit{{Key: "2#2016-06-02#8"}, {Key: "2#2016-06-02#9"}}
	q, ok := ZonePickQuality(picks, map[string]bool{"1": true, "2": true}, map[string]bool{"2016-06-02": true}, o, actual, false)
	if !ok || math.Abs(q-9) > 1e-9 {
		t.Fatalf("gain %.3f, %v: the picks had 100 rides, the baseline's 10", q, ok)
	}
	if _, ok := ZonePickQuality(picks, map[string]bool{"1": true}, map[string]bool{"2016-07-01": true}, o, actual, false); ok {
		t.Fatal("a quality was read with no rows after the origin")
	}
	slow, ok := ZonePickQuality([]Unit{{Key: "1#2016-06-02#8"}}, map[string]bool{"1": true, "2": true}, map[string]bool{"2016-06-02": true}, o, actual, true)
	if !ok || math.Abs(slow-(-0.9)) > 1e-9 {
		t.Fatalf("speed gain %.3f, %v: the pick moved at 10, the baseline's slowest last-week hour at 100 now", slow, ok)
	}
}

func TestPersonPickQualityIsThePicksRateLessARandomPick(t *testing.T) {
	picks := []Unit{{Key: "a"}, {Key: "b"}, {Key: "c"}, {Key: "d"}}
	q, ok := PersonPickQuality(picks, 0.25, map[string]bool{"a": true, "b": true, "c": true})
	if !ok || math.Abs(q-0.5) > 1e-9 {
		t.Fatalf("quality %.3f", q)
	}
	if _, ok := PersonPickQuality(picks, math.NaN(), nil); ok {
		t.Fatal("a quality was read with no base rate")
	}
}

func TestARealListIsMeasuringUntilItsWindowEnds(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "people-measure", mr.ApproveAcceptedVersion, "route")
	g.live(t, rec, nil)
	g.exec.connected[rec.RecipeID] = true
	g.lake.answer = personScores(50)
	res := g.drive(t, scoreRun(rec, "r-real", mr.ModeRun))
	m := g.output(t, res.carry[mr.BlockMeasure])
	if m.Data["windowDone"] != false || m.Sentence != "measuring, 0 of 90 days" {
		t.Fatalf("measure %v: %s", m.Data, m.Sentence)
	}
	ctx := context.Background()
	lists, _ := world.Send.Lists.Lists(ctx, rec.RecipeID)
	old := lists[0]
	old.ListDate, old.RunID = "2026-09-01", "r-old"
	if err := world.Send.Lists.Put(ctx, old); err != nil {
		t.Fatal(err)
	}
	var snap Snapshot
	if err := g.lake.GetJSON(ctx, old.ListKey, &snap); err != nil {
		t.Fatal(err)
	}
	buyers := [][]string{}
	for _, u := range snap.Units {
		if u.Arm == mr.ArmTreated {
			buyers = append(buyers, []string{u.Key})
		}
	}
	scores := personScores(50)
	g.lake.answer = func(q string) ([][]string, error) {
		if isQuery(q, "SELECT DISTINCT CAST(\"customerid\"") {
			return buyers, nil
		}
		return scores(q)
	}
	res = g.drive(t, scoreRun(rec, "r-later", mr.ModeRun))
	m = g.output(t, res.carry[mr.BlockMeasure])
	effect, ok := m.Data["effect"].(float64)
	if !ok || effect <= 0 || m.Data["windowDone"] != true || m.Data["pickQuality"] != nil || len(m.Data["listsMeasured"].([]any)) != 1 {
		t.Fatalf("real measure %v: %s", m.Data, m.Sentence)
	}
}
