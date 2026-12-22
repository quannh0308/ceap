package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/candidate"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/models/recipelists"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	DefaultWindowDays = 28
	PracticeWords     = "practice: how well it picks on past rows, nothing was sent"
)

func measureHandler() runner.Handler { return runner.Handler{Kind: runner.KindLambda, Run: runMeasure} }

// measureRead is what the measure block says about the lists it read.
type measureRead struct {
	lists    []string
	effect   *float64
	ci95     []float64
	quality  *float64
	done     bool
	sentence string
}

func runMeasure(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	data, err := mainData(b)
	if err != nil {
		return runner.Output{}, err
	}
	for _, name := range []string{"targetLists", "outcomeRows"} {
		if _, err := b.Side(name); err != nil {
			return runner.Output{}, err
		}
	}
	list, err := readUnits(ctx, data, "targetList")
	if err != nil {
		return runner.Output{}, err
	}
	s, _ := mr.Settings[mr.MeasureSettings](b.Recipe.Block(mr.BlockMeasure))
	window := cmp.Or(s.WindowDays, DefaultWindowDays)
	practice, _ := data["practice"].(bool)
	var m measureRead
	if practice {
		m, err = measurePractice(ctx, b, list, window)
	} else {
		m, err = measureReal(ctx, b, window)
	}
	if err != nil {
		return runner.Output{}, err
	}
	sentence, verdict := m.sentence, measureVerdict(m, lowerIsBetter(b.Recipe))
	if verdict == VerdictLost {
		sentence += " This is worse than the baseline."
	}
	if err := noteMeasure(ctx, b, data, sentence); err != nil {
		return runner.Output{}, err
	}
	n := int64(len(list))
	return runner.Output{Data: measureData(m, sentence, verdict), Counts: runner.Counts{In: n, Out: n}, Sentence: sentence}, nil
}

// measureData is the measure block's output data: what it measured, against what, and its verdict.
func measureData(m measureRead, sentence, verdict string) map[string]any {
	out := map[string]any{"listsMeasured": orEmpty(m.lists), "windowDone": m.done, "sentence": sentence, "effect": nil, "ci95": nil, "pickQuality": nil, "verdict": nil}
	if m.effect != nil {
		out["effect"], out["ci95"] = *m.effect, m.ci95
	}
	if m.quality != nil {
		out["pickQuality"] = *m.quality
	}
	if verdict != "" {
		out["verdict"] = verdict
	}
	return out
}

const (
	VerdictBeat = "beat"
	VerdictLost = "lost"
)

// lowerIsBetter is whether the recipe wants the lowest units, as a bottom-n select does; every other recipe wants the
// highest.
func lowerIsBetter(r mr.Recipe) bool {
	s, _ := mr.Settings[mr.SelectSettings](r.Block(mr.BlockSelect))
	return strings.HasPrefix(s.Rule, "bottom")
}

// measureVerdict is the generic judge rule for a measured result against its baseline: a pick quality beats when it
// moves the way the recipe wants, and a measured effect beats or loses only when its whole 95% interval is on one
// side of zero. It is empty when the result does not say.
func measureVerdict(m measureRead, lower bool) string {
	switch {
	case m.quality != nil && *m.quality != 0:
		if (*m.quality < 0) == lower {
			return VerdictBeat
		}
		return VerdictLost
	case m.effect != nil && len(m.ci95) == 2 && m.ci95[0] > 0:
		return VerdictBeat
	case m.effect != nil && len(m.ci95) == 2 && m.ci95[1] < 0:
		return VerdictLost
	}
	return ""
}

// noteMeasure puts the measure's words on this run's list, so the lists page reads them without reading the rows.
func noteMeasure(ctx context.Context, b *runner.BlockInput, data map[string]any, words string) error {
	day, _ := data["listDate"].(string)
	run, _ := data["listRun"].(string)
	if day == "" || run == "" {
		return nil
	}
	if _, err := world.Send.Lists.Get(ctx, b.Flow.RecipeID, day, run); errors.Is(err, recipelists.ErrNotFound) {
		return nil
	} else if err != nil {
		return transient(err)
	}
	return transient(world.Send.Lists.SetMeasure(ctx, b.Flow.RecipeID, day, run, words, world.Now().UTC().Format(time.RFC3339)))
}

func measurePractice(ctx context.Context, b *runner.BlockInput, list []Unit, window int) (measureRead, error) {
	if b.Recipe.Unit.Kind == mr.UnitZoneHour {
		return zonePickQuality(ctx, b, list)
	}
	return personPickQuality(ctx, b, list, window)
}

// zonePickQuality compares the measure in the zone-hours this recipe picked with the zone-hours the baseline "same
// hour last week" would have picked: as many, in the same zones and days, on the rows after the origin.
func zonePickQuality(ctx context.Context, b *runner.BlockInput, list []Unit) (measureRead, error) {
	picks := armRows(list, mr.ArmTreated)
	if len(picks) == 0 {
		return measureRead{sentence: PracticeWords + "; the list picked no zone-hour."}, nil
	}
	origin := readAt(picks[0].Origin)
	zones, days := map[string]bool{}, map[string]bool{}
	for j := range picks {
		u := picks[j]
		zones[u.Zone], days[u.Day] = true, true
	}
	first, last := slices.Min(slices.Collect(mapKeysOf(days))), slices.Max(slices.Collect(mapKeysOf(days)))
	from := readAt(first).AddDate(0, 0, -7).Format(time.DateOnly)
	speed := zoneMeasure(b.Recipe) == measureSpeed
	q := actualsSQL(b.Recipe.Family, 0, from, last)
	if speed {
		q = speedActualsSQL(b.Recipe.Family, from, last)
	}
	rows, err := world.Lake.Query(ctx, q)
	if err != nil {
		return measureRead{}, err
	}
	gain, ok := ZonePickQuality(picks, zones, days, origin, readActuals(rows), speed)
	if !ok {
		return measureRead{sentence: PracticeWords + "; the data holds no rows after the origin yet, so the picks are not read."}, nil
	}
	words := fmt.Sprintf("%s. The picked zone-hours had %s more rides than the zone-hours the same hour last week would pick.", sentenceCase(PracticeWords), signedPct(gain))
	if speed {
		way := "faster"
		if gain < 0 {
			way = "slower"
		}
		words = fmt.Sprintf("%s. The picked zone-hours were %.1f%% %s than the slowest zone-hours of the same hour last week.", sentenceCase(PracticeWords), math.Abs(100*gain), way)
	}
	return measureRead{quality: &gain, done: true, sentence: words}, nil
}

const measureSpeed = "speed"

func zoneMeasure(r mr.Recipe) string {
	m, _ := mr.Settings[mr.MeasureSettings](r.Block(mr.BlockMeasure))
	return cmp.Or(m.Measure, "rides")
}

// speedActualsSQL reads each zone-hour's trip speed, distance over time, from the cube cells the forecast read.
func speedActualsSQL(family, from, to string) string {
	distance := `coalesce(element_at(sums, 'distance'), element_at(sums, element_at(filter(map_keys(sums), k -> strpos(k, 'distance') > 0), 1)))`
	seconds := `coalesce(element_at(sums, '_duration'), element_at(sums, 'duration_minutes') * 60)`
	return fmt.Sprintf(`SELECT place, day, hour, sum(%s) * 3600 / nullif(sum(%s), 0) FROM %q WHERE _dataset_version = %s AND grain = 'place_hour_day' `+
		`AND hour BETWEEN 0 AND 23 AND day BETWEEN %s AND %s GROUP BY 1, 2, 3 HAVING sum(%s) > 0`,
		distance, seconds, cube.Table(family), latestVersion(family), sqlString(from), sqlString(to), seconds)
}

// ZonePickQuality is the mean actual measure of the picks against the mean of the baseline's picks of the same
// count, less one. The baseline picks the zone-hours with the most rides the same hour a week earlier, or with the
// lowest speed when lowest is set, so a negative gain on speed means the picks were slower.
func ZonePickQuality(picks []Unit, zones, days map[string]bool, origin time.Time, actual map[string]float64, lowest bool) (gain float64, ok bool) {
	var mine float64
	n := 0
	for j := range picks {
		if v, ok := actual[picks[j].Key]; ok {
			mine += v
			n++
		}
	}
	pool := baselinePool(zones, days, origin, actual)
	if n == 0 || len(pool) == 0 {
		return 0, false
	}
	slices.SortFunc(pool, func(a, b candidateHour) int {
		if lowest {
			return cmp.Or(cmp.Compare(a.base, b.base), strings.Compare(a.key, b.key))
		}
		return cmp.Or(cmp.Compare(b.base, a.base), strings.Compare(a.key, b.key))
	})
	pool = pool[:min(n, len(pool))]
	var theirs float64
	for _, c := range pool {
		theirs += c.real
	}
	if theirs == 0 {
		return 0, false
	}
	return round4((mine/float64(n))/(theirs/float64(len(pool))) - 1), true
}

// candidateHour is one zone-hour the baseline could pick: its rides a week earlier and its rides on the day.
type candidateHour struct {
	key        string
	base, real float64
}

// baselinePool are the zone-hours after the origin in the picked zones and days that have a row a week earlier.
func baselinePool(zones, days map[string]bool, origin time.Time, actual map[string]float64) []candidateHour {
	var pool []candidateHour
	for key, real := range actual {
		parts := strings.Split(key, "#")
		if len(parts) != 3 || !zones[parts[0]] || !days[parts[1]] {
			continue
		}
		at, _ := time.Parse(time.DateOnly, parts[1])
		hour := 0
		_, _ = fmt.Sscan(parts[2], &hour)
		at = at.Add(time.Duration(hour) * time.Hour)
		if !at.After(origin) {
			continue
		}
		week := at.AddDate(0, 0, -7)
		base, ok := actual[fmt.Sprintf("%s#%s#%d", parts[0], week.Format(time.DateOnly), week.Hour())]
		if ok {
			pool = append(pool, candidateHour{key, base, real})
		}
	}
	return pool
}

func mapKeysOf(m map[string]bool) func(func(string) bool) {
	return func(yield func(string) bool) {
		for k := range m {
			if !yield(k) {
				return
			}
		}
	}
}

func armRows(list []Unit, arm string) []Unit {
	var out []Unit
	for j := range list {
		u := list[j]
		if u.Arm == arm {
			out = append(out, u)
		}
	}
	return out
}

// repeatSQL lists the buyers with an order in the window after a day, from the plan's orders table.
func repeatSQL(r mr.Recipe, from string, days int) (sqlText string, ok bool) {
	c, err := mr.Compile(r)
	if err != nil || c.Plan == nil || c.Plan.Orders == nil || c.Plan.Orders.Person == "" {
		return "", false
	}
	o := c.Plan.Orders
	t := "ds_" + o.Dataset
	start, _ := time.Parse(time.DateOnly, from)
	return fmt.Sprintf(`SELECT DISTINCT CAST(%q AS varchar) FROM %q WHERE _dataset_version = (SELECT max(_dataset_version) FROM %q) `+
		`AND CAST(%q AS date) > DATE %s AND CAST(%q AS date) <= DATE %s`, o.Person, t, t, o.Ordered, sqlString(from), o.Ordered,
		sqlString(start.AddDate(0, 0, days).Format(time.DateOnly))), true
}

func buyersAfter(ctx context.Context, r mr.Recipe, from string, days int) (buyers map[string]bool, read bool, err error) {
	q, ok := repeatSQL(r, from, days)
	if !ok {
		return nil, false, nil
	}
	rows, err := world.Lake.Query(ctx, q)
	if err != nil {
		return nil, true, err
	}
	out := map[string]bool{}
	for _, row := range rows {
		if len(row) > 0 {
			out[row[0]] = true
		}
	}
	return out, true, nil
}

// personPickQuality is the success rate of the picks against the rate of a random pick of the same size, which is
// the rate of every buyer known on the as-of day.
func personPickQuality(ctx context.Context, b *runner.BlockInput, list []Unit, window int) (measureRead, error) {
	day := asOf(b.Flow)
	buyers, ok, err := buyersAfter(ctx, b.Recipe, day, window)
	if err != nil {
		return measureRead{}, err
	}
	if !ok {
		return measureRead{sentence: PracticeWords + "; this recipe's outcome is not read by the measure block yet."}, nil
	}
	base, err := baseRate(ctx, b.Recipe, day)
	if err != nil {
		return measureRead{}, err
	}
	q, ok := PersonPickQuality(armRows(list, mr.ArmTreated), base, buyers)
	if !ok {
		return measureRead{sentence: PracticeWords + "; no picked unit has rows after the as-of day."}, nil
	}
	return measureRead{quality: &q, done: true, sentence: fmt.Sprintf("%s. The share of picks that reached the outcome was %s percentage points against a random pick of the same size.",
		sentenceCase(PracticeWords), signedPts(100*q))}, nil
}

// PersonPickQuality is the outcome rate of the picks less the base rate of a random pick.
func PersonPickQuality(picks []Unit, base float64, success map[string]bool) (gain float64, ok bool) {
	if len(picks) == 0 || math.IsNaN(base) {
		return 0, false
	}
	hits := 0
	for j := range picks {
		u := picks[j]
		if success[u.Key] {
			hits++
		}
	}
	return round4(float64(hits)/float64(len(picks)) - base), true
}

// baseRate is the share of the buyers known on the as-of day who order again in the window.
func baseRate(ctx context.Context, r mr.Recipe, day string) (float64, error) {
	c, err := mr.Compile(r)
	if err != nil || c.Plan == nil || c.Plan.Orders == nil {
		return math.NaN(), nil
	}
	o, window := c.Plan.Orders, cmp.Or(c.Plan.Outcomes[0].HorizonDays, DefaultWindowDays)
	t := "ds_" + o.Dataset
	end := addDays(day, window)
	q := fmt.Sprintf(`WITH b AS (SELECT CAST(%q AS varchar) AS p, max(CASE WHEN CAST(%q AS date) <= DATE %s THEN 1 ELSE 0 END) AS known, `+
		`max(CASE WHEN CAST(%q AS date) > DATE %s AND CAST(%q AS date) <= DATE %s THEN 1 ELSE 0 END) AS again FROM %q `+
		`WHERE _dataset_version = (SELECT max(_dataset_version) FROM %q) AND %q IS NOT NULL GROUP BY 1) `+
		`SELECT CAST(sum(again) AS double) / nullif(count(*), 0) FROM b WHERE known = 1`,
		o.Person, o.Ordered, sqlString(day), o.Ordered, sqlString(day), o.Ordered, sqlString(end), t, t, o.Person)
	rows, err := world.Lake.Query(ctx, q)
	if err != nil {
		return 0, err
	}
	if len(rows) == 0 || len(rows[0]) == 0 {
		return math.NaN(), nil
	}
	return textNumber(rows[0][0]), nil
}

// measureReal reads every real list of the recipe whose window has ended and says how far along the newest is.
func measureReal(ctx context.Context, b *runner.BlockInput, window int) (measureRead, error) {
	lists, err := world.Send.Lists.Lists(ctx, b.Flow.RecipeID)
	if err != nil {
		return measureRead{}, transient(err)
	}
	today := asOf(b.Flow)
	var due []recipelists.List
	var waiting *recipelists.List
	for i := range lists {
		l := lists[i]
		if l.Practice || l.SendState != stateSent {
			continue
		}
		end := addDays(l.ListDate, window)
		if end <= today {
			due = append(due, l)
		} else if waiting == nil {
			waiting = &lists[i]
		}
	}
	if len(due) == 0 {
		if waiting == nil {
			return measureRead{sentence: "No sent list to measure yet."}, nil
		}
		return measureRead{sentence: fmt.Sprintf("measuring, %d of %d days", daysBetween(waiting.ListDate, today), window)}, nil
	}
	var treated, held []Unit
	var names []string
	for j := range due {
		l := due[j]
		var s Snapshot
		if err := world.Lake.GetJSON(ctx, l.ListKey, &s); err != nil {
			return measureRead{}, err
		}
		treated, held = append(treated, armRows(s.Units, mr.ArmTreated)...), append(held, armRows(s.Units, mr.ArmHoldout)...)
		names = append(names, l.ListDate+"#"+l.RunID)
	}
	if b.Recipe.Unit.Kind == mr.UnitZoneHour {
		return zoneEffect(ctx, b, treated, held, names)
	}
	return personEffect(ctx, b, due, treated, held, names, window)
}

// zoneEffect is the 48g matched-pair read: each treated zone-hour's rides against its forecast, less its held twin's,
// with a 95% interval over pairs.
func zoneEffect(ctx context.Context, b *runner.BlockInput, treated, held []Unit, names []string) (measureRead, error) {
	pp := cube.PeakPush{}
	var forecast []cube.ForecastPoint
	zones, days := map[string]bool{}, map[string]bool{}
	for i := range treated {
		t := &treated[i]
		heldZone := ""
		if i < len(held) {
			heldZone = held[i].Zone
		}
		at := readAt(t.At)
		pp.Slots = append(pp.Slots, cube.PeakSlot{Zone: t.Zone, At: at, Held: heldZone})
		forecast = append(forecast, cube.ForecastPoint{Zone: t.Zone, At: at, Rides: t.Values["rides"], Speed: t.Values["speed"]})
		zones[t.Zone], zones[heldZone], days[t.Day] = true, true, true
	}
	for j := range held {
		h := held[j]
		forecast = append(forecast, cube.ForecastPoint{Zone: h.Zone, At: readAt(h.At), Rides: h.Values["rides"], Speed: h.Values["speed"]})
	}
	rows, err := world.Lake.Query(ctx, afterSQL(b.Recipe.Family, zones, days))
	if err != nil {
		return measureRead{}, err
	}
	reads := cube.ReadPeakPush(pp, forecast, cube.ReadAfter(rows), cube.StrengthProven)
	r := reads.Rides
	if r.Pairs == 0 {
		return measureRead{lists: names, done: true, sentence: "The window ended, but the data holds no rows for both zones of any pair."}, nil
	}
	e := r.EffectPct
	return measureRead{lists: names, effect: &e, ci95: []float64{r.LowPct, r.HighPct}, done: true,
		sentence: fmt.Sprintf("Rides in pushed zone-hours moved %s points against their held twins (95%% interval %s to %s, %d pairs).", signedPts(e), signedPts(r.LowPct), signedPts(r.HighPct), r.Pairs)}, nil
}

func afterSQL(family string, zones, days map[string]bool) string {
	return fmt.Sprintf(`SELECT place, day, hour, sum("rows"), CAST(NULL AS double), sum(coalesce(element_at(sums, '_duration'), element_at(sums, 'duration_minutes') * 60)) `+
		`FROM %q WHERE _dataset_version = %s AND grain = 'place_hour_day' AND place IN (%s) AND day IN (%s) GROUP BY 1, 2, 3`,
		cube.Table(family), latestVersion(family), quotedSet(zones), quotedSet(days))
}

func quotedSet(set map[string]bool) string {
	keys := slices.Sorted(mapKeysOf(set))
	for i, k := range keys {
		keys[i] = sqlString(k)
	}
	return strings.Join(keys, ", ")
}

// personEffect is treated against holdout on the outcome rows after the list day, with UpliftInterval.
func personEffect(ctx context.Context, b *runner.BlockInput, due []recipelists.List, treated, held []Unit, names []string, window int) (measureRead, error) {
	buyers, ok, err := buyersAfter(ctx, b.Recipe, due[len(due)-1].ListDate, window)
	if err != nil {
		return measureRead{}, err
	}
	if !ok {
		return measureRead{lists: names, done: true, sentence: "The window ended; this recipe's outcome is not read by the measure block yet."}, nil
	}
	e, ci := PersonEffect(treated, held, buyers)
	return measureRead{lists: names, effect: &e, ci95: ci, done: true,
		sentence: fmt.Sprintf("Treated people reached the outcome %s points more often than held-out people (95%% interval %s to %s).", signedPts(100*e), signedPts(100*ci[0]), signedPts(100*ci[1]))}, nil
}

// PersonEffect is the treated rate less the holdout rate with its 95% interval.
func PersonEffect(treated, held []Unit, success map[string]bool) (effect float64, ci95 []float64) {
	arm := func(units []Unit) candidate.ArmResult {
		r := candidate.ArmResult{Outcomes: len(units)}
		for j := range units {
			u := units[j]
			if success[u.Key] {
				r.Successes++
			}
		}
		return r
	}
	t, h := arm(treated), arm(held)
	ci := candidate.UpliftInterval(t, h)
	rate := func(a candidate.ArmResult) float64 {
		if a.Outcomes == 0 {
			return 0
		}
		return float64(a.Successes) / float64(a.Outcomes)
	}
	return round4(rate(t) - rate(h)), []float64{round4(ci[0]), round4(ci[1])}
}

func addDays(day string, n int) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, n).Format(time.DateOnly)
}

func daysBetween(from, to string) int {
	a, errA := time.Parse(time.DateOnly, from)
	b, errB := time.Parse(time.DateOnly, to)
	if errA != nil || errB != nil {
		return 0
	}
	return max(int(b.Sub(a).Hours()/24), 0)
}

func sentenceCase(s string) string { return strings.ToUpper(s[:1]) + s[1:] }

func signedPct(v float64) string { return signedPts(100*v) + "%" }

func signedPts(v float64) string {
	if math.Abs(v) < 0.05 {
		return "0.0"
	}
	return fmt.Sprintf("%+.1f", v)
}
