package main

import (
	"context"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"pgregory.net/rapid"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var origin = time.Date(2016, 12, 31, 23, 0, 0, 0, time.UTC)

// forecastRows are a forecast run of zones 1 to n over 14 days from the origin: rides per zone-hour with a daily
// shape, its speed, and a peak mark on the busy and slow hours, as the forecast finder writes them.
func forecastRows(n, seed int) [][]string {
	var rows [][]string
	for z := 1; z <= n; z++ {
		for h := 1; h <= 14*24; h++ {
			at := origin.Add(time.Duration(h) * time.Hour)
			band := "1-7"
			if h > 7*24 {
				band = "8-14"
			}
			rides := float64(30+5*z) * (1 + math.Sin(float64(at.Hour()+seed)/24*2*math.Pi))
			speed := 20 - rides/40
			peak := rides > float64(55+8*z) && (at.Hour()+z)%3 == 0
			ts := at.Format("2006-01-02 15:04:05.000000") + " UTC"
			o := origin.Format("2006-01-02 15:04:05.000000") + " UTC"
			rows = append(rows,
				[]string{fmt.Sprint(z), ts, band, "rides", fmt.Sprint(rides), fmt.Sprint(rides * 0.8), fmt.Sprint(rides * 1.2), fmt.Sprint(peak), o, "model"},
				[]string{fmt.Sprint(z), ts, band, "speed", fmt.Sprint(speed), fmt.Sprint(speed * 0.9), fmt.Sprint(speed * 1.1), "false", o, "model"})
		}
	}
	return rows
}

func forecastLake(rows [][]string) func(q string) ([][]string, error) {
	return func(q string) ([][]string, error) {
		switch {
		case isQuery(q, "GROUP BY 1, 2 ORDER BY max(written_at)"):
			return [][]string{{"2", "run-1", origin.Format("2006-01-02 15:04:05.000000") + " UTC"}}, nil
		case isQuery(q, "__find_forecast") && isQuery(q, "run_id = 'run-1'"):
			return rows, nil
		}
		return nil, nil
	}
}

var zonePairs = []mr.Pair{{Treated: "1", Held: "2"}, {Treated: "4", Held: "3"}, {Treated: "5", Held: "6"}, {Treated: "8", Held: "7"}, {Treated: "99", Held: "9"}}

func TestThePeakListEqualsTheProposedPeakPushOnTheSameForecastAndPairs(t *testing.T) {
	g := newRig(t)
	rec := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	g.live(t, rec, zonePairs)
	rows := forecastRows(10, 0)
	g.lake.answer = forecastLake(rows)
	in := scoreRun(rec, "r-peak", mr.ModePractice)
	in.Origin = "2016-12-31"
	res := g.drive(t, in)
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	arm := g.output(t, res.carry[mr.BlockArm])
	list := g.units(t, arm, "targetList")
	sel := g.output(t, res.carry[mr.BlockSelect])
	if got := fmt.Sprint(sel.Data["droppedPairs"]); got != "[99 with 9]" {
		t.Fatalf("dropped pairs %s", got)
	}
	want := peakPushSlots(t, rows)
	treated, twins := listSlots(list)
	for _, s := range want {
		if !twins[s.twin] {
			t.Fatalf("slot %s has no held twin at the same hour", s.slot)
		}
	}
	if strings.Join(treated, ",") != joinSlots(want) || len(treated) == 0 || len(treated) > cube.PeakSlots {
		t.Fatalf("treated slots\n%v\nwant the peak push's\n%v", treated, joinSlots(want))
	}
	send := g.output(t, res.carry[mr.BlockSend])
	if send.Data["practice"] != true || send.Data["sent"].(float64) != 0 || g.invokes != 0 {
		t.Fatalf("a practice run sent: %v, %d calls", send.Data, g.invokes)
	}
}

type slot struct{ slot, twin string }

// peakPushSlots are the slots today's peak push proposes on the same forecast and pairs.
func peakPushSlots(t *testing.T, rows [][]string) []slot {
	t.Helper()
	var guidance []cube.GuidancePair
	for _, p := range zonePairs {
		guidance = append(guidance, cube.GuidancePair{Treated: p.Treated, Held: p.Held})
	}
	units := forecastUnits(rows, "rides")
	pp, err := cube.ProposePeakPush(cube.PeakInput{Dataset: "nyc_yellow", Version: 2, Points: forecastPoints(units), Pairs: guidance})
	if err != nil {
		t.Fatal(err)
	}
	var out []slot
	for i := range pp.Slots {
		s := &pp.Slots[i]
		out = append(out, slot{s.Zone + "@" + s.At.Format(time.RFC3339), fmt.Sprintf("%s#%s#%d", s.Held, s.At.Format(time.DateOnly), s.At.Hour())})
	}
	return out
}

func joinSlots(s []slot) string {
	var parts []string
	for _, x := range s {
		parts = append(parts, x.slot)
	}
	return strings.Join(parts, ",")
}

func listSlots(list []Unit) (treated []string, twins map[string]bool) {
	twins = map[string]bool{}
	for i := range list {
		u := &list[i]
		if u.Arm == mr.ArmTreated {
			treated = append(treated, u.Zone+"@"+readAt(u.At).Format(time.RFC3339))
		} else {
			twins[u.Key] = true
		}
	}
	return treated, twins
}

func TestProofTwoKeepsTenSlowZoneHoursADayWithEnoughRides(t *testing.T) {
	g := newRig(t)
	rec := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	rec.RecipeID = "nyc-yellow-slow-zone-hours"
	rec.Blocks[mr.BlockTarget] = mr.Block{Source: "default", Version: 1, Settings: []byte(`{"measures":["speed","rides"],"horizonDays":14}`)}
	rec.Blocks[mr.BlockFilter] = mr.Block{Source: "default", Version: 1, Settings: []byte(`{"rules":[{"name":"busy","rule":"rides >= 50"}]}`)}
	rec.Blocks[mr.BlockSelect] = mr.Block{Source: "default", Version: 1, Settings: []byte(`{"rule":"bottom_n_per_group","n":10,"group":"day"}`)}
	rec.Blocks[mr.BlockSend] = mr.Block{Source: "default", Version: 1, Settings: []byte(`{"kind":"list_only"}`)}
	rec.Approve = mr.ApproveAcceptedVersion
	g.live(t, rec, zonePairs)
	g.lake.answer = forecastLake(forecastRows(10, 3))
	res := g.drive(t, scoreRun(rec, "r-slow", mr.ModePractice))
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	picked := g.units(t, g.output(t, res.carry[mr.BlockSelect]), "picked")
	perDay := map[string]int{}
	for _, u := range picked {
		perDay[u.Day]++
		if u.Values["rides"] < 50 {
			t.Fatalf("picked %s with %.1f rides", u.Key, u.Values["rides"])
		}
	}
	for day, n := range perDay {
		if n != 10 {
			t.Fatalf("%s has %d zone-hours, want 10", day, n)
		}
	}
	if len(perDay) < 14 {
		t.Fatalf("only %d days picked", len(perDay))
	}
	filter := g.output(t, res.carry[mr.BlockFilter])
	if filter.Counts.Rejected == 0 || filter.Data["rejectedBy"].(map[string]any)["rule:busy"] == nil {
		t.Fatalf("the rule rejected nothing: %+v", filter.Data["rejectedBy"])
	}
}

// drawGates draws scored units and the gate each one meets, if any.
func drawGates(t *rapid.T) ([]Unit, gates) {
	n := rapid.IntRange(0, 60).Draw(t, "n")
	g := gates{person: true, purpose: mr.PurposeClassify, exclude: map[string]bool{}, cooldown: map[string]bool{}, optedOut: map[string]bool{}, trust: map[string]bool{}}
	e, _ := parseRule("score >= 0.2")
	g.rules = []namedRule{{"floor", e}}
	sets := []map[string]bool{g.exclude, g.cooldown, g.optedOut, g.trust}
	units := make([]Unit, 0, n)
	for i := range n {
		key := fmt.Sprintf("c%03d", i)
		score := rapid.Float64Range(-0.2, 1.2).Draw(t, "score")
		if i%7 == 0 && rapid.Bool().Draw(t, "nan") {
			score = math.NaN()
		}
		units = append(units, Unit{Key: key, Score: score, Rows: 1})
		if k := rapid.IntRange(0, 5).Draw(t, "gate"); k < len(sets) {
			sets[k][key] = true
		}
	}
	return units, g
}

func checkReasons(t *rapid.T, kept, rejected []Unit, g gates) {
	for i := range rejected {
		if rejected[i].Reason == "" || strings.Contains(rejected[i].Reason, ",") {
			t.Fatalf("unit %s has reason %q", rejected[i].Key, rejected[i].Reason)
		}
	}
	for i := range kept {
		if u := &kept[i]; rejectReason(*u, g) != "" {
			t.Fatalf("kept %+v", *u)
		}
	}
}

func TestEveryRejectedUnitHasOneReasonAndKeptPlusRejectedIsScored(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		units, g := drawGates(t)
		kept, rejected, by := applyGates(units, g)
		var sum int64
		for _, c := range by {
			sum += c
		}
		if len(kept)+len(rejected) != len(units) || sum != int64(len(rejected)) {
			t.Fatalf("kept %d + rejected %d != scored %d, reasons sum %d", len(kept), len(rejected), len(units), sum)
		}
		checkReasons(t, kept, rejected, g)
	})
}

func TestAZoneHourIsOneUnitWithAllItsRowsAndOnlyQualityAndRulesApply(t *testing.T) {
	units := forecastUnits(forecastRows(2, 0), "rides")
	if len(units) != 2*14*24 || units[0].Rows != 2 {
		t.Fatalf("%d units, first holds %d rows", len(units), units[0].Rows)
	}
	g := gates{purpose: mr.PurposeForecast, exclude: map[string]bool{units[0].Key: true}, optedOut: map[string]bool{units[1].Key: true}}
	units[2].Score = -1
	kept, rejected, by := applyGates(units, g)
	if len(rejected) != 1 || by[ReasonBadScore] != 1 || len(kept) != len(units)-1 {
		t.Fatalf("zone-hours rejected %v", by)
	}
}

func drawScores(t *rapid.T) [][]string {
	n := rapid.IntRange(1, 40).Draw(t, "n")
	scores := make([][]string, 0, n)
	for i := range n {
		scores = append(scores, []string{fmt.Sprintf("p%03d", i), fmt.Sprint(rapid.Float64Range(0, 1).Draw(t, "s"))})
	}
	return scores
}

func TestNoHoldoutRowIsEverSent(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		g := newRigQuiet()
		defer g.restore()
		rec := personRecipe(t, "prop-people", mr.ApproveAcceptedVersion, "route")
		scores := drawScores(t)
		g.lake.answer = func(q string) ([][]string, error) {
			if isQuery(q, "find_anomalies") {
				return nil, errNoTable
			}
			return scores, nil
		}
		g.exec.connected[rec.RecipeID] = true
		if err := g.liveQuiet(rec); err != nil {
			t.Fatal(err)
		}
		res := g.driveQuiet(scoreRun(rec, "r-prop", mr.ModeRun))
		if res.state != mr.RunPassed {
			t.Fatalf("flow %s: %v", res.state, res.err)
		}
		var env runner.Envelope
		_ = g.lake.GetJSON(context.Background(), res.carry[mr.BlockSend], &env)
		list, _ := readUnits(context.Background(), env.Data, "targetList")
		for i := range list {
			if u := &list[i]; u.Arm == mr.ArmHoldout && (u.SentAt != "" || u.SendStatus != "") {
				t.Fatalf("holdout row %+v was sent", *u)
			}
		}
	})
}

func TestAPracticeScoreReadsTheForecastTheLiveModelMadeAtTheOrigin(t *testing.T) {
	g := newRig(t)
	rec := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	g.live(t, rec, zonePairs)
	finder, own := forecastRows(10, 0), forecastRows(10, 5)
	at := origin.Format("2006-01-02 15:04:05.000000") + " UTC"
	g.lake.answer = func(q string) ([][]string, error) {
		switch {
		case isQuery(q, "__find_forecast_replay") && isQuery(q, "GROUP BY 1, 2"):
			if !isQuery(q, "run_id = 'nyc-yellow-busy-zone-hours-m1'") {
				return nil, nil
			}
			return [][]string{{"2", "nyc-yellow-busy-zone-hours-m1", at}}, nil
		case isQuery(q, "__find_forecast_replay") && isQuery(q, "run_id = 'nyc-yellow-busy-zone-hours-m1'"):
			return own, nil
		}
		return forecastLake(finder)(q)
	}
	in := scoreRun(rec, "r-own", mr.ModePractice)
	in.Origin = "2016-12-31"
	res := g.drive(t, in)
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	score := g.output(t, res.carry[mr.BlockScore])
	if !strings.Contains(score.Sentence, "model version 1 made on the practice day 2016-12-31") {
		t.Fatalf("score read %q", score.Sentence)
	}
	got := g.units(t, score, "scores")
	want := forecastUnits(own, "rides")
	if len(got) != len(want) || got[0].Values["rides"] != want[0].Values["rides"] {
		t.Fatalf("score read %d units, first %v; want the model's own %d, first %v", len(got), got[0].Values, len(want), want[0].Values)
	}

	other := scoreRun(rec, "r-other", mr.ModePractice)
	other.Origin = "2016-11-30"
	res = g.drive(t, other)
	if s := g.output(t, res.carry[mr.BlockScore]).Sentence; !strings.Contains(s, "No forecast starts at 2016-11-30") {
		t.Fatalf("an origin the model did not forecast from read %q", s)
	}
}

func TestAPracticeScoreOfBuyersReadsTheScoresTheLiveModelMadeAtTheAsOfDay(t *testing.T) {
	g := newRig(t)
	rec := personRecipe(t, "repeat-own", mr.ApproveAcceptedVersion, "list_only")
	rec.Blocks[mr.BlockSend] = mr.Block{Source: "default", Version: 1, Settings: []byte(`{"kind":"list_only"}`)}
	g.live(t, rec, nil)
	shared, own := personScores(40), personScores(30)
	g.lake.answer = func(q string) ([][]string, error) {
		if isQuery(q, `"score_online_retail_full_recipe_repeat_own"`) {
			if !isQuery(q, "DATE '2011-09-01'") || !isQuery(q, "s.model_version = 1") {
				t.Errorf("the practice score read %s", q)
			}
			return own(q)
		}
		return shared(q)
	}
	in := scoreRun(rec, "r-own-buyers", mr.ModePractice)
	in.Origin = "2011-09-01"
	res := g.drive(t, in)
	if res.state != mr.RunPassed {
		t.Fatalf("flow %s: %v", res.state, res.err)
	}
	score := g.output(t, res.carry[mr.BlockScore])
	if score.Sentence != "Read the scores of 30 customers that model version 1 wrote." {
		t.Fatalf("score read %q", score.Sentence)
	}

	res = g.drive(t, scoreRun(rec, "r-run-buyers", mr.ModeRun))
	if s := g.output(t, res.carry[mr.BlockScore]).Sentence; !strings.Contains(s, "Read the scores of 40 customers") {
		t.Fatalf("a run-mode score read %q", s)
	}
}
