package cube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"hash/fnv"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

const (
	// GuidanceZones is how many of the busiest zones the guidance pairs come from: half are treated.
	GuidanceZones = 30
	// PairWeeks and PowerWeeks are the pre-period the live pairs are matched on and its last weeks the A/A read uses.
	PairWeeks  = 20
	PowerWeeks = 8
	// GuidanceWeeks is the test's stated duration and TargetPct the smallest effect on rides it must be able to see.
	GuidanceWeeks = 4
	TargetPct     = 5.0
	MinPairs      = 4
	MaxNeedWeeks  = 52
	GuidanceShare = 0.5
	guidanceBand  = "day"
	guidanceHours = "7:00 to 18:59"

	ReplayLabel   = "replay, not a test"
	NoNewData     = "This test cannot report: no new data"
	TestNeedsData = "A test needs new data"
	z975          = 1.959964
	z80           = 0.841621
)

// Guidance is the guidance program CEAP proposes for a trip family: what it sends, to which zones and hours, the fixed
// matched pairs with one zone of each held out, the power check and the replay of a past window.
type Guidance struct {
	Kind     string         `json:"kind"`
	Executor string         `json:"executor"`
	Goal     string         `json:"goal"`
	Metric   string         `json:"metric"`
	Message  string         `json:"message"`
	Schedule string         `json:"schedule"`
	Hours    string         `json:"hours"`
	Share    float64        `json:"share"`
	Seed     string         `json:"seed"`
	From     string         `json:"from"`
	To       string         `json:"to"`
	Pairs    []GuidancePair `json:"pairs"`
	Power    Power          `json:"power"`
	Conflict string         `json:"conflict,omitempty"`
	Replay   *TestRead      `json:"replay,omitempty"`
	NewData  string         `json:"newData"`
	DataEnd  string         `json:"dataEnd"`
	SQL      string         `json:"sql"`
	Numbers  numbers        `json:"numbers"`
	Text     string         `json:"text"`
	Refused  string         `json:"refused,omitempty"`
}

// GuidancePair is one matched pair of zones that do not touch: one treated, one held out, fixed for the whole test.
type GuidancePair struct {
	Treated     string  `json:"treated"`
	Held        string  `json:"held"`
	TreatedName string  `json:"treatedName,omitempty"`
	HeldName    string  `json:"heldName,omitempty"`
	Rides       float64 `json:"rides"`
	HeldRides   float64 `json:"heldRides"`
	Speed       float64 `json:"speed"`
	HeldSpeed   float64 `json:"heldSpeed"`
}

// Power is the A/A read with the fixed pairs: the noise of the per-pair difference and the smallest effect the test
// can see in its duration at 80% power and 5% two-sided.
type Power struct {
	Weeks     int     `json:"weeks"`
	Pairs     int     `json:"pairs"`
	SDPct     float64 `json:"sdPct"`
	MDEPct    float64 `json:"mdePct"`
	TargetPct float64 `json:"targetPct"`
	Duration  int     `json:"duration"`
	NeedWeeks int     `json:"needWeeks"`
	Passed    bool    `json:"passed"`
	Text      string  `json:"text"`
	between   float64
	within    float64
}

// TestRead is one read of the test: the mean per-pair difference with its 95% interval over pairs. A replay is a past
// window read as if a test had run; it is never proven by test.
type TestRead struct {
	Label     string    `json:"label"`
	Strength  string    `json:"strength"`
	From      string    `json:"from"`
	To        string    `json:"to"`
	Weeks     int       `json:"weeks"`
	Pairs     int       `json:"pairs"`
	EffectPct float64   `json:"effectPct"`
	LowPct    float64   `json:"lowPct"`
	HighPct   float64   `json:"highPct"`
	PerPair   []float64 `json:"perPair"`
	HalfHigh  float64   `json:"halfHigh"`
	Stopped   bool      `json:"stopped"`
	Text      string    `json:"text"`
}

// zoneWeek is one zone's weekday daytime rides per weekday in one week, with its trip speed sums and the weekdays it covers.
type zoneWeek struct {
	rides, dist, dur float64
	days             int
}

type weekly struct {
	weeks []string
	zones map[string]map[string]zoneWeek
	days  map[string]int
}

func guidanceSQL(p Plan, from, to string) string {
	return fmt.Sprintf(`SELECT CAST(date_trunc('week', CAST(day AS date)) AS varchar) AS week, place, sum("rows") AS "rows", `+
		`sum(coalesce(element_at(sums, %s), 0)) AS "s_d", sum(coalesce(element_at(sums, '_duration'), 0)) AS "s_t", count(DISTINCT day) AS "days" `+
		`FROM %q WHERE %s AND day_type = 'weekday' AND extra = %s AND day BETWEEN %s AND %s GROUP BY 1, 2 ORDER BY 1, 2`,
		lit(p.Distance), Table(p.Dataset), where(p, "place_day"), lit(guidanceBand), lit(from), lit(to))
}

func readWeekly(rows [][]string, zones int) weekly {
	w := weekly{zones: map[string]map[string]zoneWeek{}, days: map[string]int{}}
	for _, r := range rows {
		if len(r) < 6 || len(r[0]) < 10 {
			continue
		}
		week, place := r[0][:10], strings.TrimSuffix(r[1], ".0")
		if id, err := strconv.Atoi(place); err != nil || id < 1 || (zones > 0 && id > zones) {
			continue
		}
		if w.zones[place] == nil {
			w.zones[place] = map[string]zoneWeek{}
		}
		zw := zoneWeek{rides: mustFloat(r[2]), dist: mustFloat(r[3]), dur: mustFloat(r[4]), days: int(mustFloat(r[5]))}
		w.zones[place][week] = zw
		w.days[week] = max(w.days[week], zw.days)
	}
	w.perWeekday()
	return w
}

// perWeekday turns each zone's weekly rides into rides per weekday, so a week with a holiday or at the edge of the
// data reads like a full one, and keeps the weeks with at least 3 weekdays.
func (w *weekly) perWeekday() {
	for wk, d := range w.days {
		if d >= 3 {
			w.weeks = append(w.weeks, wk)
		}
		for _, weeks := range w.zones {
			if zw, ok := weeks[wk]; ok {
				zw.rides /= float64(d)
				weeks[wk] = zw
			}
		}
	}
	slices.Sort(w.weeks)
}

// zoneStats are a zone's mean weekly rides and its trip speed over a run of weeks.
func (w weekly) zoneStats(zone string, weeks []string) (rides, speed float64) {
	var d, t float64
	for _, wk := range weeks {
		zw := w.zones[zone][wk]
		rides += zw.rides
		d += zw.dist
		t += zw.dur
	}
	if t > 0 {
		speed = d * secondsPerHour / t
	}
	return rides / float64(max(len(weeks), 1)), speed
}

// MatchPairs pairs the busiest zones by pre-period volume and trip speed, never two zones that touch, and holds out
// one zone of each pair by a coin read from the seed. The pairs stay fixed for the whole test.
func MatchPairs(w weekly, weeks []string, touching map[[2]string]bool, seed string, n int) []GuidancePair {
	all := w.busiest(weeks, n)
	var lv, sp []float64
	for _, z := range all {
		lv, sp = append(lv, math.Log(z.rides)), append(sp, z.speed)
	}
	sdl, sds := math.Max(sdOf(lv), 1e-9), math.Max(sdOf(sp), 1e-9)
	used := map[string]bool{}
	var out []GuidancePair
	for i, a := range all {
		if used[a.id] {
			continue
		}
		best := nearest(all, i, used, touching, sdl, sds)
		if best < 0 {
			continue
		}
		b := all[best]
		used[a.id], used[b.id] = true, true
		p := GuidancePair{Treated: a.id, Held: b.id, Rides: a.rides, HeldRides: b.rides, Speed: a.speed, HeldSpeed: b.speed}
		if coin(seed, a.id, b.id) {
			p = GuidancePair{Treated: b.id, Held: a.id, Rides: b.rides, HeldRides: a.rides, Speed: b.speed, HeldSpeed: a.speed}
		}
		out = append(out, p)
	}
	return out
}

// zoneMean is one zone's mean weekday rides and trip speed over the matching weeks.
type zoneMean struct {
	id           string
	rides, speed float64
}

// busiest are the n zones with the most rides over the weeks, busiest first.
func (w weekly) busiest(weeks []string, n int) []zoneMean {
	var all []zoneMean
	for z := range w.zones {
		if r, s := w.zoneStats(z, weeks); r > 0 && s > 0 {
			all = append(all, zoneMean{z, r, s})
		}
	}
	slices.SortFunc(all, func(a, b zoneMean) int { return cmp.Or(cmp.Compare(b.rides, a.rides), strings.Compare(a.id, b.id)) })
	return all[:min(n, len(all))]
}

// nearest is the unused zone after i closest to it in log rides and trip speed that does not touch it, or -1.
func nearest(all []zoneMean, i int, used map[string]bool, touching map[[2]string]bool, sdl, sds float64) int {
	a, best, bestD := all[i], -1, math.Inf(1)
	for j := i + 1; j < len(all); j++ {
		b := all[j]
		if used[b.id] || touching[pairKey(a.id, b.id)] {
			continue
		}
		if d := math.Hypot((math.Log(a.rides)-math.Log(b.rides))/sdl, (a.speed-b.speed)/sds); d < bestD {
			best, bestD = j, d
		}
	}
	return best
}

func pairKey(a, b string) [2]string {
	if a > b {
		a, b = b, a
	}
	return [2]string{a, b}
}

func touchSet(pairs [][2]string) map[[2]string]bool {
	out := make(map[[2]string]bool, len(pairs))
	for _, p := range pairs {
		out[pairKey(p[0], p[1])] = true
	}
	return out
}

func coin(seed, a, b string) bool {
	h := fnv.New64a()
	_, _ = h.Write([]byte(seed + "|" + a + "|" + b))
	return h.Sum64()%2 == 1
}

// weekDiffs are the per-pair weekly differences, in percentage points: the treated zone's rides against its own base
// less the held-out zone's rides against its base. The base is the weeks right before the read, so a slow trend that
// differs between the two zones adds little.
func weekDiffs(w weekly, pairs []GuidancePair, base, read []string) [][]float64 {
	out := make([][]float64, len(pairs))
	for i, p := range pairs {
		tb, _ := w.zoneStats(p.Treated, base)
		hb, _ := w.zoneStats(p.Held, base)
		if tb <= 0 || hb <= 0 {
			continue
		}
		for _, wk := range read {
			t, h := w.zones[p.Treated][wk].rides, w.zones[p.Held][wk].rides
			out[i] = append(out[i], 100*(t/tb-h/hb))
		}
	}
	return out
}

// PowerCheck runs the A/A read on the last weeks before the start with the fixed pairs, the first half as the base and
// the second as the "after" of a test that sent nothing. It splits the noise of a
// pair's mean difference into a part between pairs and a weekly part, so the smallest effect it can see falls with the
// duration, and it refuses a test whose target is below that effect.
func PowerCheck(diffs [][]float64, target float64, duration int) Power {
	var means, within []float64
	weeks := 0
	for _, d := range diffs {
		if len(d) < 2 {
			continue
		}
		means = append(means, meanOf(d))
		s := sdOf(d)
		within = append(within, s*s)
		weeks = max(weeks, len(d))
	}
	pw := Power{Weeks: weeks, Pairs: len(means), TargetPct: target, Duration: duration}
	if len(means) < MinPairs {
		pw.Text = fmt.Sprintf("Only %d pairs have weeks to read; the power check needs %d.", len(means), MinPairs)
		return pw
	}
	pw.within = meanOf(within)
	v := sdOf(means)
	pw.between = math.Max(0, v*v-pw.within/float64(weeks))
	pw.MDEPct = round(pw.mde(duration), 1)
	pw.SDPct = round(math.Sqrt(pw.between+pw.within/float64(duration)), 1)
	pw.Passed = pw.MDEPct <= target
	pw.NeedWeeks = duration
	if !pw.Passed {
		pw.NeedWeeks = 0
		for d := duration + 1; d <= MaxNeedWeeks; d++ {
			if pw.mde(d) <= target {
				pw.NeedWeeks = d
				break
			}
		}
	}
	return pw
}

func (pw Power) mde(weeks int) float64 {
	df := float64(pw.Pairs - 1)
	return (tQuantile(z975, df) + tQuantile(z80, df)) * math.Sqrt((pw.between+pw.within/float64(weeks))/float64(pw.Pairs))
}

// tQuantile is Student's t quantile for the normal quantile z, by the Cornish-Fisher series in 1/df.
func tQuantile(z, df float64) float64 {
	z3, z5, z7 := z*z*z, math.Pow(z, 5), math.Pow(z, 7)
	return z + (z3+z)/(4*df) + (5*z5+16*z3+3*z)/(96*df*df) + (3*z7+19*z5+17*z3-15*z)/(384*df*df*df)
}

// ReadTest is the effect over a window: each pair's mean weekly difference, then their mean with a 95% interval over
// pairs. The half-way read stops the program when its upper bound is below zero.
func ReadTest(diffs [][]float64, label, strength string) TestRead {
	r := TestRead{Label: label, Strength: strength}
	for _, d := range diffs {
		if len(d) > 0 {
			r.PerPair = append(r.PerPair, round(meanOf(d), 2))
			r.Weeks = max(r.Weeks, len(d))
		}
	}
	r.Pairs = len(r.PerPair)
	if r.Pairs < 2 {
		return r
	}
	r.EffectPct, r.LowPct, r.HighPct = interval(r.PerPair)
	var half [][]float64
	for _, d := range diffs {
		if k := (len(d) + 1) / 2; k > 0 {
			half = append(half, d[:k])
		}
	}
	var hm []float64
	for _, d := range half {
		hm = append(hm, meanOf(d))
	}
	_, _, r.HalfHigh = interval(hm)
	r.Stopped = r.HalfHigh < 0
	return r
}

func interval(x []float64) (mean, lo, hi float64) {
	m := meanOf(x)
	h := tQuantile(z975, float64(len(x)-1)) * sdOf(x) / math.Sqrt(float64(len(x)))
	return round(m, 1), round(m-h, 1), round(m+h, 1)
}

func meanOf(x []float64) float64 {
	var s float64
	for _, v := range x {
		s += v
	}
	return s / float64(max(len(x), 1))
}

func sdOf(x []float64) float64 {
	if len(x) < 2 {
		return 0
	}
	m := meanOf(x)
	var s float64
	for _, v := range x {
		s += (v - m) * (v - m)
	}
	return math.Sqrt(s / float64(len(x)-1))
}

// goalConflict warns when the goal makes guidance a bad idea: moving rides away from busy hours or zones lowers
// revenue when the shifted rides do not come back.
func goalConflict(goal string) string {
	g := strings.ToLower(goal)
	for _, w := range []string{"revenue", "money", "fare", "income", "earn"} {
		if strings.Contains(g, w) {
			return "This may lower revenue: shifted rides may not come back. Pick the goal metric, rides or revenue, before the start."
		}
	}
	return ""
}

// lastYearWindows are the replay's pairing months and its "after" month: January to May and June of the data's last
// full year.
func lastYearWindows(months []string) (pairFrom, pairTo, afterFrom, afterTo string, ok bool) {
	years := map[string]int{}
	for _, m := range months {
		years[m[:4]]++
	}
	var full []string
	for y, n := range years {
		if n == 12 {
			full = append(full, y)
		}
	}
	if len(full) == 0 {
		return "", "", "", "", false
	}
	y := slices.Max(full)
	return y + "-01-01", y + "-05-31", y + "-06-01", y + "-06-30", true
}

// TestEnd is the last data date a test started on a day reads: its stated duration in weeks.
func TestEnd(start string) string { return addDays(start, 7*GuidanceWeeks-1) }

func addDays(day string, n int) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.AddDate(0, 0, n).Format(time.DateOnly)
}

// guidancePlan builds the guidance program from the cube's place by day grain: live pairs on the last weeks of the
// data with their power check, and a replay that picks pairs on January to May of the last full year and reads June.
func (g grammar) guidancePlan(ctx context.Context, e Enriched, goal string) (*Guidance, error) {
	months := g.notes.months
	if len(months) == 0 {
		return nil, nil
	}
	end := monthEnd(months[len(months)-1])
	from := addDays(end, -7*(PairWeeks+2))
	pf, pt, af, at, hasReplay := lastYearWindows(months)
	if hasReplay && pf < from {
		from = pf
	}
	sqlText := guidanceSQL(g.p, from, end)
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return nil, err
	}
	w := readWeekly(toStrings(rows), e.Zones)
	h, held := g.ready(SourceHolidays)
	if held {
		w.weeks = withoutHolidayWeeks(w.weeks, h.Holidays)
	}
	if len(w.weeks) < PairWeeks {
		return nil, nil
	}
	touching := touchSet(e.Pairs)
	gd := &Guidance{Kind: "guidance", Executor: "route", Goal: goal, Metric: "rides per weekday hour, " + guidanceHours, Hours: "weekdays " + guidanceHours,
		Message: "Busy here now: riders are waiting in these zones.", Schedule: "once a day at 06:00 UTC, with the zone list for weekdays " + guidanceHours, Share: GuidanceShare,
		Seed: fmt.Sprintf("%s/%d", g.p.Dataset, g.p.Version), SQL: sqlText, Numbers: newNumbers(), Conflict: goalConflict(goal)}
	livePairs(gd, w, touching)
	g.namePairs(gd.Pairs)
	gd.DataEnd = end
	gd.NewData = fmt.Sprintf("%s: the data ends %s, and the test reads only rows dated after its start.", TestNeedsData, end)
	if hasReplay {
		gd.Replay = replay(w, touching, gd.Seed, pf, pt, af, at)
	}
	guidanceWords(gd, len(e.Pairs))
	return gd, nil
}

// RecipePairsSQL is the weekly zone read a model recipe's pair step matches on: the same read as the guidance plan,
// over the PairWeeks+2 weeks before the end of the data.
func RecipePairsSQL(p Plan, dataEnd string) string {
	return guidanceSQL(p, addDays(dataEnd, -7*(PairWeeks+2)), dataEnd)
}

// RecipePairs are the matched pairs of one model recipe version: the guidance plan's live pairs, matched on the last
// PairWeeks weeks without holiday weeks, with the recipe's own seed, so a new data version never re-pairs them.
func RecipePairs(rows [][]string, zones int, holidays []Holiday, touching [][2]string, seed string) (pairs []GuidancePair, from, to string) {
	w := readWeekly(rows, zones)
	w.weeks = withoutHolidayWeeks(w.weeks, holidays)
	if len(w.weeks) < PairWeeks {
		return nil, "", ""
	}
	live := w.weeks[len(w.weeks)-PairWeeks:]
	return MatchPairs(w, live, touchSet(touching), seed, GuidanceZones), live[0], addDays(live[len(live)-1], 6)
}

// namePairs puts the zone lookup's names on the pairs, so a person reads Midtown Center, not 161.
func (g grammar) namePairs(pairs []GuidancePair) {
	for i := range pairs {
		pairs[i].TreatedName, pairs[i].HeldName = g.names[pairs[i].Treated].name, g.names[pairs[i].Held].name
	}
}

// monthEnd is the last day of a YYYY-MM month.
func monthEnd(month string) string {
	t, err := time.Parse(time.DateOnly, month+"-01")
	if err != nil {
		return month
	}
	return t.AddDate(0, 1, -1).Format(time.DateOnly)
}

// livePairs matches the pairs on the last weeks of the data and runs the A/A read on their last 8 weeks.
func livePairs(gd *Guidance, w weekly, touching map[[2]string]bool) {
	live := w.weeks[len(w.weeks)-PairWeeks:]
	gd.From, gd.To = live[0], addDays(live[len(live)-1], 6)
	gd.Pairs = MatchPairs(w, live, touching, gd.Seed, GuidanceZones)
	aa := live[PairWeeks-PowerWeeks:]
	half := PowerWeeks / 2
	gd.Power = PowerCheck(weekDiffs(w, gd.Pairs, aa[:half], aa[half:]), TargetPct, GuidanceWeeks)
	gd.Power.Weeks = PowerWeeks
}

// withoutHolidayWeeks leaves out the weeks that hold a federal holiday: a holiday moves business and home zones by
// different amounts, which a matched pair would read as noise.
func withoutHolidayWeeks(weeks []string, h []Holiday) []string {
	return slices.DeleteFunc(slices.Clone(weeks), func(wk string) bool {
		end := addDays(wk, 6)
		return slices.ContainsFunc(h, func(d Holiday) bool { return d.Day >= wk && d.Day <= end })
	})
}

func weeksIn(w weekly, from, to string) []string {
	var out []string
	for _, wk := range w.weeks {
		if wk >= from && wk <= to {
			out = append(out, wk)
		}
	}
	return out
}

// replay reads a past window as if a test had run on it: no guidance was sent, so it proves the pairing, the power
// check and the report, never an effect.
func replay(w weekly, touching map[[2]string]bool, seed, pf, pt, af, at string) *TestRead {
	pairWeeks, after := weeksIn(w, pf, pt), weeksIn(w, af, at)
	if len(pairWeeks) < PowerWeeks+2 || len(after) == 0 {
		return nil
	}
	pairs := MatchPairs(w, pairWeeks, touching, seed+"/replay", GuidanceZones)
	r := ReadTest(weekDiffs(w, pairs, pairWeeks[len(pairWeeks)-GuidanceWeeks:], after), ReplayLabel, StrengthObserved)
	r.From, r.To = after[0], addDays(after[len(after)-1], 6)
	r.Text = fmt.Sprintf("Replay, not a test: pairs picked on %s to %s, %s read as after. No guidance was sent, so this shows the pairing and the report, not an effect.",
		pf[:7], pt[:7], af[:7])
	return &r
}

// ReadGuidanceTest is the outcome of a started test: only weeks whose data dates fall inside the test window count,
// whatever version they came in. With no week inside the window it cannot report; it is proven by test only once the
// stated duration is read.
func ReadGuidanceTest(w weekly, gd Guidance, start string) TestRead {
	end := TestEnd(start)
	inside := weeksIn(w, start, end)
	if len(inside) == 0 {
		return TestRead{Label: "test", Strength: "", Text: NoNewData}
	}
	var base []string
	for _, wk := range w.weeks {
		if wk < start {
			base = append(base, wk)
		}
	}
	base = base[max(0, len(base)-GuidanceWeeks):]
	strength := ""
	if len(inside) >= GuidanceWeeks {
		strength = StrengthProven
	}
	r := ReadTest(weekDiffs(w, gd.Pairs, base, inside), "test", strength)
	r.From, r.To = start, end
	return r
}

// guidanceWords says the plan in plain words; every number it says is in its numbers.
func guidanceWords(gd *Guidance, touching int) {
	n := gd.Numbers
	pw := gd.Power
	parts := []string{fmt.Sprintf("%s pairs of zones that do not touch, matched on weekday rides and trip speed over %s weeks; one zone of each pair is held out.",
		fmtN(n.put("pairs", float64(len(gd.Pairs)), 0), 0), fmtN(n.put("pair_weeks", PairWeeks, 0), 0))}
	n.put("touching", float64(touching), 0)
	if pw.Pairs >= MinPairs {
		parts = append(parts, fmt.Sprintf("Power check on the last %s weeks with the same pairs: the test can see an effect of %s%% in %s weeks; the target is %s%%.",
			fmtN(n.put("power_weeks", float64(pw.Weeks), 0), 0), fmtN(n.put("mde", pw.MDEPct, 1), 1), fmtN(n.put("weeks", GuidanceWeeks, 0), 0), fmtN(n.put("target", pw.TargetPct, 1), 1)))
	} else {
		parts = append(parts, pw.Text)
	}
	if !pw.Passed {
		gd.Refused = fmt.Sprintf("CEAP refuses this test: a %s%% effect is below what %s weeks can see (%s%%).",
			fmtN(pw.TargetPct, 1), fmtN(GuidanceWeeks, 0), fmtN(pw.MDEPct, 1))
		if pw.NeedWeeks > 0 {
			gd.Refused += fmt.Sprintf(" It would need %s weeks.", fmtN(n.put("need_weeks", float64(pw.NeedWeeks), 0), 0))
		} else {
			gd.Refused += fmt.Sprintf(" Even %s weeks would not be enough.", fmtN(n.put("max_weeks", MaxNeedWeeks, 0), 0))
		}
	}
	if r := gd.Replay; r != nil && r.Pairs > 1 {
		parts = append(parts, fmt.Sprintf("%s: mean per-pair difference %s points, 95%% interval %s to %s, over %s pairs.", sentence(ReplayLabel),
			signedPts(n.put("replay_effect", r.EffectPct, 1)), signedPts(n.put("replay_low", r.LowPct, 1)), signedPts(n.put("replay_high", r.HighPct, 1)),
			fmtN(n.put("replay_pairs", float64(r.Pairs), 0), 0)))
	}
	gd.Text = strings.Join(parts, " ")
}

func signedPts(v float64) string {
	if v > 0 {
		return "+" + fmtN(v, 1)
	}
	return fmtN(v, 1)
}

const (
	// PeakSlots is how many forecast peak zone-hours a peak push targets, at least PeakGapHours apart in one zone.
	PeakSlots    = 10
	PeakGapHours = 2
	PeakDays     = 7
	// PeakBand is the forecast band the peaks are picked from: days 1 to 7 after the origin.
	PeakBand = "1-7"
	// LeadMinutes is how long before the peak hour the push is sent; the owner can set MinLead to MaxLead.
	LeadMinutes   = 45
	MinLead       = 15
	MaxLead       = 120
	AudienceLabel = "rides expected, not people reached"
	NoWaits       = "Wait times: not in this data. Your app can send them back."
	StateProposed = "proposed"
	KindPeakPush  = "peak_push"
	pushTemplate  = "Heavy traffic expected in %s around %s. Trips may be slow. Leave earlier or plan another way."
	feeTemplate   = "A peak fee of %s applies from %s to %s."
)

// feeWords are the words a push may hold only when a fee policy covers its zone and hour: CEAP never computes or
// guesses a fee. Every rider-facing message of every action uses the same list.
var feeWords = program.FeeWords

// PeakFee is the owner's peak fee policy: the zones and hours it covers, its amount and the dates it holds.
type PeakFee struct {
	Zones    []string `json:"zones"`
	Hours    []int    `json:"hours"`
	Amount   float64  `json:"amount"`
	Currency string   `json:"currency"`
	From     string   `json:"from,omitempty"`
	To       string   `json:"to,omitempty"`
	SetBy    string   `json:"setBy,omitempty"`
	SetAt    string   `json:"setAt,omitempty"`
}

var (
	currencyCode = regexp.MustCompile(`^[A-Z]{3}$`)
	zoneID       = regexp.MustCompile(`^\d{1,6}$`)
)

// Validate refuses a policy CEAP could not read a fee from: no zone, no hour, an hour outside 0 to 23, a negative
// amount, a currency that is not a three-letter code or a date range that ends before it starts.
func (f PeakFee) Validate() error {
	switch {
	case len(f.Zones) == 0 || len(f.Hours) == 0:
		return errors.New("a peak fee policy needs at least one zone and one hour")
	case slices.ContainsFunc(f.Zones, func(z string) bool { return !zoneID.MatchString(z) }):
		return errors.New("every zone must be a zone id")
	case slices.ContainsFunc(f.Hours, func(h int) bool { return h < 0 || h > 23 }):
		return errors.New("every hour must be from 0 to 23")
	case math.IsNaN(f.Amount) || math.IsInf(f.Amount, 0) || f.Amount < 0:
		return errors.New("the amount must be zero or more")
	case !currencyCode.MatchString(f.Currency):
		return errors.New("the currency must be a three-letter code such as USD")
	}
	for _, d := range []string{f.From, f.To} {
		if _, err := time.Parse(time.DateOnly, d); d != "" && err != nil {
			return fmt.Errorf("date %q is not YYYY-MM-DD", d)
		}
	}
	if f.From != "" && f.To != "" && f.To < f.From {
		return errors.New("the policy ends before it starts")
	}
	return nil
}

// Covers is whether the policy holds for a zone at an hour: the zone and the hour are listed and the day is inside
// its dates.
func (f *PeakFee) Covers(zone string, at time.Time) bool {
	if f == nil || !slices.Contains(f.Zones, zone) || !slices.Contains(f.Hours, at.Hour()) {
		return false
	}
	day := at.Format(time.DateOnly)
	return (f.From == "" || day >= f.From) && (f.To == "" || day <= f.To)
}

// line is the fee sentence for a covered hour: the amount read from the policy and the run of policy hours around it.
func (f *PeakFee) line(at time.Time) string {
	from, to := at.Hour(), at.Hour()
	for from > 0 && slices.Contains(f.Hours, from-1) {
		from--
	}
	for to < 23 && slices.Contains(f.Hours, to+1) {
		to++
	}
	return fmt.Sprintf(feeTemplate, fmtN(f.Amount, 2)+" "+f.Currency, clock(from), clock(to+1))
}

func clock(h int) string { return fmt.Sprintf("%02d:00", h%24) }

// CheckPushText refuses a push text that names a fee, a price or a surcharge when no fee policy covers its zone and
// hour, and a reworded text that lost its zone name or its hour.
func CheckPushText(text, zone, zoneName string, at time.Time, fee *PeakFee) error {
	if !fee.Covers(zone, at) && feeWords.MatchString(text) {
		return fmt.Errorf("the text names a fee, price or surcharge, and no fee policy covers zone %s at %s", zone, clock(at.Hour()))
	}
	if !strings.Contains(text, zoneName) || !strings.Contains(text, clock(at.Hour())) {
		return fmt.Errorf("the text must keep the zone %q and the hour %s", zoneName, clock(at.Hour()))
	}
	return nil
}

// ForecastPoint is one zone-hour of the forecast finder's output: rides with its 80% interval, speed, and whether the
// finder marked it a peak (rides at or above the zone's 90th percentile hour and speed at or below its 25th).
type ForecastPoint struct {
	Zone        string    `json:"zone"`
	At          time.Time `json:"at"`
	Rides       float64   `json:"rides"`
	Low         float64   `json:"low"`
	High        float64   `json:"high"`
	Speed       float64   `json:"speed,omitempty"`
	Peak        bool      `json:"peak"`
	Origin      time.Time `json:"origin"`
	Method      string    `json:"method"`
	JudgePassed bool      `json:"judgePassed"`
}

// ForecastTable is the forecast finder's output table of a family.
func ForecastTable(dataset string) string { return "ds_" + dataset + "__find_forecast" }

// PeakSQL reads the first forecast band of the latest forecast run of one version: rides and speed per zone-hour,
// with the rides interval and the peak mark.
func PeakSQL(dataset string, version int) string {
	t := ForecastTable(dataset)
	return peakSQL(t, version, fmt.Sprintf(`(SELECT max_by(run_id, written_at) FROM %q WHERE _dataset_version = %d)`, t, version))
}

func peakSQL(table string, version int, run string) string {
	return fmt.Sprintf(`WITH f AS (SELECT * FROM %q WHERE _dataset_version = %d AND grain = 'place_hour_day' AND band = '`+PeakBand+`' `+
		`AND run_id = %s) `+
		`SELECT series, CAST(at AS varchar), max(CASE WHEN measure = 'rides' THEN value END), max(CASE WHEN measure = 'rides' THEN low END), `+
		`max(CASE WHEN measure = 'rides' THEN high END), max(CASE WHEN measure = 'speed' THEN value END), bool_or(measure = 'rides' AND peak), `+
		`CAST(max(origin) AS varchar), max(method), bool_and(judge_passed) FROM f GROUP BY 1, 2 ORDER BY 1, 2`, table, version, run)
}

// ReadForecast reads PeakSQL's rows; a row with a bad zone or time is left out.
func ReadForecast(rows [][]string) []ForecastPoint {
	var out []ForecastPoint
	for _, r := range rows {
		if len(r) < 10 {
			continue
		}
		zone, at := strings.TrimSuffix(r[0], ".0"), readTime(r[1])
		if !zoneID.MatchString(zone) || at.IsZero() {
			continue
		}
		out = append(out, ForecastPoint{Zone: zone, At: at, Rides: mustFloat(r[2]), Low: mustFloat(r[3]), High: mustFloat(r[4]), Speed: mustFloat(r[5]),
			Peak: r[6] == "true", Origin: readTime(r[7]), Method: r[8], JudgePassed: r[9] == "true"})
	}
	return out
}

func readTime(s string) time.Time {
	s = strings.TrimSuffix(s, " UTC")
	for _, layout := range []string{"2006-01-02 15:04:05.999999", time.DateTime, time.RFC3339} {
		if t, err := time.Parse(layout, s); err == nil {
			return t.UTC()
		}
	}
	return time.Time{}
}

// PeakSlot is one target zone-hour of a peak push and the held-out zone of its pair at the same hour.
type PeakSlot struct {
	Zone     string    `json:"zone"`
	Name     string    `json:"name"`
	At       time.Time `json:"at"`
	SendAt   time.Time `json:"sendAt"`
	Rides    float64   `json:"rides"`
	Low      float64   `json:"low"`
	High     float64   `json:"high"`
	Held     string    `json:"held"`
	HeldName string    `json:"heldName"`
	Text     string    `json:"text"`
	FeeLine  string    `json:"feeLine,omitempty"`
}

// Audience is the forecast rides in the target zone-hours with the sum of their 80% bounds. The taxi data has no
// rider id, so it is never a count of people.
type Audience struct {
	Rides float64 `json:"rides"`
	Low   float64 `json:"low"`
	High  float64 `json:"high"`
	Label string  `json:"label"`
	// Reached is the number of devices the owner's route says it reached, once it sends one back.
	Reached *int `json:"reached,omitempty"`
}

// PeakPush is the model-driven push CEAP proposes for a trip family: the forecast peaks in zones that have a matched
// pair, a text per zone-hour, the send times, the held-out zones and how it is read. It waits for a person's Accept;
// CEAP sends nothing itself and holds no device token.
type PeakPush struct {
	Kind        string     `json:"kind"`
	PlanID      string     `json:"planId"`
	State       string     `json:"state"`
	Label       string     `json:"label,omitempty"`
	Route       string     `json:"route"`
	LeadMinutes int        `json:"leadMinutes"`
	Slots       []PeakSlot `json:"slots"`
	Control     []string   `json:"control"`
	Audience    Audience   `json:"audience"`
	Method      string     `json:"method"`
	Measure     string     `json:"measure"`
	Waits       string     `json:"waits"`
	Stop        string     `json:"stop"`
	FeePolicy   bool       `json:"feePolicy"`
	Text        string     `json:"text"`
	SQL         string     `json:"sql"`
}

// PeakInput is what a peak push is built from: the forecast, the 46d pairs, the owner's fee policy when one is set,
// the zone names, the lead time and whether the forecast is a replay of a past window.
type PeakInput struct {
	Dataset     string
	Version     int
	Points      []ForecastPoint
	Pairs       []GuidancePair
	Fee         *PeakFee
	Names       map[string]string
	LeadMinutes int
	Replay      bool
	SQL         string
}

// ErrNoPeaks is a forecast with no peak in a zone that has a matched pair: CEAP proposes no push.
var ErrNoPeaks = errors.New("the forecast marks no peak in a zone that has a matched pair")

// ProposePeakPush builds the peak push: the top PeakSlots peak zone-hours by forecast rides in the next PeakDays, in
// treated zones only, at least PeakGapHours apart in one zone, each sent LeadMinutes before its hour.
func ProposePeakPush(in PeakInput) (*PeakPush, error) {
	lead := cmp.Or(in.LeadMinutes, LeadMinutes)
	if lead < MinLead || lead > MaxLead {
		return nil, fmt.Errorf("the lead time must be %d to %d minutes, got %d", MinLead, MaxLead, lead)
	}
	held := map[string]string{}
	for _, p := range in.Pairs {
		held[p.Treated] = p.Held
	}
	picked := PickPeaks(in.Points, held)
	if len(picked) == 0 {
		return nil, ErrNoPeaks
	}
	pp := &PeakPush{Kind: KindPeakPush, State: StateProposed, Route: "webhook", LeadMinutes: lead, Method: picked[0].Method, FeePolicy: in.Fee != nil,
		Waits: NoWaits, SQL: in.SQL, Audience: Audience{Label: AudienceLabel}}
	if in.Replay {
		pp.Label = ReplayLabel
	}
	for i := range picked {
		f := &picked[i]
		s, err := peakSlot(f, held[f.Zone], in, lead)
		if err != nil {
			return nil, err
		}
		pp.Slots = append(pp.Slots, s)
		pp.Audience.Rides, pp.Audience.Low, pp.Audience.High = pp.Audience.Rides+s.Rides, pp.Audience.Low+s.Low, pp.Audience.High+s.High
	}
	pp.Control = controlZones(pp.Slots)
	pp.PlanID = planID(in.Dataset, in.Version, pp.Slots)
	peakWords(pp)
	return pp, nil
}

// PickPeaks are the marked peaks of the first PeakDays after the forecast origin in zones that have a held-out pair,
// busiest first, at least PeakGapHours apart in one zone, at most PeakSlots, returned in time order.
func PickPeaks(points []ForecastPoint, held map[string]string) []ForecastPoint {
	var cand []ForecastPoint
	for i := range points {
		if f := &points[i]; f.Peak && held[f.Zone] != "" && !f.At.Before(f.Origin) && f.At.Before(f.Origin.AddDate(0, 0, PeakDays)) {
			cand = append(cand, *f)
		}
	}
	slices.SortFunc(cand, func(a, b ForecastPoint) int {
		return cmp.Or(cmp.Compare(b.Rides, a.Rides), strings.Compare(a.Zone, b.Zone), a.At.Compare(b.At))
	})
	var out []ForecastPoint
	for i := range cand {
		f := &cand[i]
		near := func(o ForecastPoint) bool { return o.Zone == f.Zone && math.Abs(o.At.Sub(f.At).Hours()) < PeakGapHours }
		if len(out) < PeakSlots && !slices.ContainsFunc(out, near) {
			out = append(out, *f)
		}
	}
	slices.SortFunc(out, func(a, b ForecastPoint) int { return cmp.Or(a.At.Compare(b.At), strings.Compare(a.Zone, b.Zone)) })
	return out
}

func peakSlot(f *ForecastPoint, held string, in PeakInput, lead int) (PeakSlot, error) {
	s := PeakSlot{Zone: f.Zone, Name: zoneName(in.Names, f.Zone), At: f.At, SendAt: f.At.Add(-time.Duration(lead) * time.Minute),
		Rides: round(f.Rides, 0), Low: round(f.Low, 0), High: round(f.High, 0), Held: held, HeldName: zoneName(in.Names, held)}
	s.Text = fmt.Sprintf(pushTemplate, s.Name, clock(f.At.Hour()))
	if in.Fee.Covers(f.Zone, f.At) {
		s.FeeLine = in.Fee.line(f.At)
		s.Text += " " + s.FeeLine
	}
	return s, CheckPushText(s.Text, f.Zone, s.Name, f.At, in.Fee)
}

func zoneName(names map[string]string, zone string) string {
	if n := names[zone]; n != "" {
		return n
	}
	return "zone " + zone
}

func controlZones(slots []PeakSlot) []string {
	var out []string
	for i := range slots {
		if s := &slots[i]; !slices.Contains(out, s.Held) {
			out = append(out, s.Held)
		}
	}
	return out
}

func planID(dataset string, version int, slots []PeakSlot) string {
	h := fnv.New64a()
	_, _ = fmt.Fprintf(h, "%s/%d", dataset, version)
	for i := range slots {
		s := &slots[i]
		_, _ = fmt.Fprintf(h, "|%s@%s", s.Zone, s.At.Format(time.RFC3339))
	}
	return fmt.Sprintf("pp-%016x", h.Sum64())
}

// peakWords says the plan in plain words: what is sent where and when, the audience as rides, the control and how
// it is read.
func peakWords(pp *PeakPush) {
	first, last := pp.Slots[0], pp.Slots[len(pp.Slots)-1]
	pp.Text = fmt.Sprintf("Push a heavy-traffic warning for %d peak zone-hours from %s to %s, each sent %d minutes before its hour. "+
		"About %s rides expected (80%% bounds summed: %s to %s), %s. %d zones are held out and get no push.",
		len(pp.Slots), first.At.Format("Mon 2 Jan 2006 15:04"), last.At.Format("Mon 2 Jan 2006 15:04"), pp.LeadMinutes,
		fmtN(pp.Audience.Rides, 0), fmtN(pp.Audience.Low, 0), fmtN(pp.Audience.High, 0), AudienceLabel, len(pp.Control))
	pp.Measure = "After the window, CEAP reads rides and speed per target and held-out zone-hour from new data versions; " +
		"the effect is the mean of the pair differences with a 95% interval."
	pp.Stop = "CEAP stops at the half-way read when the 95% upper bound on rides is below zero."
	if pp.Label != "" {
		pp.Text = sentence(pp.Label) + ": " + pp.Text
	}
	if !pp.FeePolicy {
		pp.Text += " No fee is named: no fee policy is set."
	}
}

// ZoneHour is one zone-hour as a new data version shows it.
type ZoneHour struct {
	Zone  string
	At    time.Time
	Rides float64
	Speed float64
}

// PushReads are the rides and speed reads of an accepted peak push.
type PushReads struct {
	Rides TestRead `json:"rides"`
	Speed TestRead `json:"speed"`
	Waits string   `json:"waits"`
}

// ReadPeakPush reads a peak push from new data: for each pair, each slot's actual rides and speed against the
// forecast, treated less held out, in percentage points; then their mean with a 95% interval over pairs. A slot with
// no row or no forecast on either side is left out.
func ReadPeakPush(pp PeakPush, forecast []ForecastPoint, after []ZoneHour, strength string) PushReads {
	fc, act := map[string]ForecastPoint{}, map[string]ZoneHour{}
	for i := range forecast {
		f := &forecast[i]
		fc[slotKey(f.Zone, f.At)] = *f
	}
	for _, a := range after {
		act[slotKey(a.Zone, a.At)] = a
	}
	byPair := map[string][2][]float64{}
	for i := range pp.Slots {
		s := &pp.Slots[i]
		t, okT := act[slotKey(s.Zone, s.At)]
		h, okH := act[slotKey(s.Held, s.At)]
		tf, hf := fc[slotKey(s.Zone, s.At)], fc[slotKey(s.Held, s.At)]
		if !okT || !okH || tf.Rides <= 0 || hf.Rides <= 0 {
			continue
		}
		k := s.Zone + "|" + s.Held
		d := byPair[k]
		d[0] = append(d[0], 100*(t.Rides/tf.Rides-h.Rides/hf.Rides))
		if tf.Speed > 0 && hf.Speed > 0 {
			d[1] = append(d[1], 100*(t.Speed/tf.Speed-h.Speed/hf.Speed))
		}
		byPair[k] = d
	}
	var rides, speed [][]float64
	for _, k := range slices.Sorted(maps.Keys(byPair)) {
		rides, speed = append(rides, byPair[k][0]), append(speed, byPair[k][1])
	}
	label := cmp.Or(pp.Label, "test")
	return PushReads{Rides: ReadTest(rides, label, strength), Speed: ReadTest(speed, label, strength), Waits: NoWaits}
}

func slotKey(zone string, at time.Time) string { return zone + "@" + at.UTC().Format(time.RFC3339) }

const (
	// RiskTimes and MinRiskFraud are the bar a merchant pattern passes: a fraud share at least RiskTimes the overall
	// share, with at least MinRiskFraud fraud rows.
	RiskTimes     = 5.0
	MinRiskFraud  = 20
	WarningDays   = 30
	WarningShare  = 0.5
	KindWarning   = "merchant_warning"
	warningText   = "We saw unusual activity at some %s. Check your recent payments and tell us if one is not yours."
	syntheticNote = "This card data is synthetic with injected fraud: the finding describes the data."
)

// stolenWords are words a merchant warning never holds: it warns about a seller pattern, never says a card is stolen.
var stolenWords = regexp.MustCompile(`(?i)\b(stolen|steal|theft|thief|compromised|hacked|cloned)\b`)

// merchantTypes names a few merchant category codes (ISO 18245) in plain words; any other code is named by number.
var merchantTypes = map[string]string{
	"5045": "computer and software", "5192": "book, magazine and newspaper", "5311": "department store", "5411": "grocery", "5541": "fuel station", "5812": "restaurant",
	"5912": "pharmacy", "4829": "money transfer", "5732": "electronics", "7011": "hotel", "4121": "taxi",
}

// MerchantRate is one merchant code's measured rows and fraud rows in the base table.
type MerchantRate struct {
	MCC   string `json:"mcc"`
	Rows  int64  `json:"rows"`
	Fraud int64  `json:"fraud"`
}

// MerchantSQL measures rows and fraud rows per merchant code over one version of a card table.
func MerchantSQL(dataset string, version int, mcc, label string) string {
	return fmt.Sprintf(`SELECT CAST(%q AS varchar), count(*), sum(CAST(%q AS bigint)) FROM %q WHERE _dataset_version = %d GROUP BY 1 ORDER BY 1`,
		mcc, label, "ds_"+dataset, version)
}

// ReadMerchants reads MerchantSQL's rows.
func ReadMerchants(rows [][]string) []MerchantRate {
	var out []MerchantRate
	for _, r := range rows {
		if len(r) >= 3 && r[0] != "" {
			out = append(out, MerchantRate{MCC: r[0], Rows: int64(mustFloat(r[1])), Fraud: int64(mustFloat(r[2]))})
		}
	}
	return out
}

// RiskyMerchant is the merchant warning CEAP proposes for card data: the merchant code, its measured fraud share
// against the overall share, the cards seen there in the last WarningDays of data with half held out at random, and
// the text the issuer's own system sends. It waits for a person's Accept.
type RiskyMerchant struct {
	Kind      string  `json:"kind"`
	PlanID    string  `json:"planId"`
	State     string  `json:"state"`
	Label     string  `json:"label,omitempty"`
	MCC       string  `json:"mcc"`
	Type      string  `json:"type"`
	Rows      int64   `json:"rows"`
	Fraud     int64   `json:"fraud"`
	Share     float64 `json:"share"`
	Overall   float64 `json:"overall"`
	Times     float64 `json:"times"`
	Cards     int64   `json:"cards"`
	Holdout   float64 `json:"holdout"`
	Message   string  `json:"message"`
	Measure   string  `json:"measure"`
	Text      string  `json:"text"`
	Synthetic string  `json:"synthetic,omitempty"`
	SQL       string  `json:"sql"`
}

// ErrNoRiskyMerchant is card data with no merchant pattern over the bar, or an anomaly finder whose judge failed.
var ErrNoRiskyMerchant = errors.New("no merchant code passes the risk bar")

// PickRiskyMerchant is the merchant code with the most fraud rows among those whose fraud share is at least
// RiskTimes the overall share with at least MinRiskFraud fraud rows. It picks none when the anomaly finder's judge
// failed, so a warning stands only on a finder that flags fraud-heavy cards.
func PickRiskyMerchant(rates []MerchantRate, finderPassed bool) (MerchantRate, float64, error) {
	var rows, fraud int64
	for _, r := range rates {
		rows, fraud = rows+r.Rows, fraud+r.Fraud
	}
	if !finderPassed || rows == 0 || fraud == 0 {
		return MerchantRate{}, 0, ErrNoRiskyMerchant
	}
	overall := float64(fraud) / float64(rows)
	var best MerchantRate
	for _, r := range rates {
		if r.Fraud >= MinRiskFraud && float64(r.Fraud)/float64(r.Rows) >= RiskTimes*overall && r.Fraud > best.Fraud {
			best = r
		}
	}
	if best.MCC == "" {
		return MerchantRate{}, 0, ErrNoRiskyMerchant
	}
	return best, overall, nil
}

// MerchantCodes are the merchant codes CEAP names in words, the same names the merchant warning uses.
func MerchantCodes() map[string]string { return maps.Clone(merchantTypes) }

// MerchantType names a merchant code's sellers in plain words.
func MerchantType(mcc string) string {
	if t := merchantTypes[mcc]; t != "" {
		return t + " sellers"
	}
	return "sellers with merchant code " + mcc
}

// CheckWarningText refuses a warning that says a card is stolen.
func CheckWarningText(text string) error {
	if stolenWords.MatchString(text) {
		return errors.New("a merchant warning must not say a card is stolen")
	}
	return nil
}

// ProposeRiskyMerchant builds the warning from the picked code, its overall share and the count of cards seen there
// in the last WarningDays of data.
func ProposeRiskyMerchant(dataset string, version int, m MerchantRate, overall float64, cards int64, synthetic bool, sqlText string) (*RiskyMerchant, error) {
	share := float64(m.Fraud) / float64(m.Rows)
	w := &RiskyMerchant{Kind: KindWarning, State: StateProposed, MCC: m.MCC, Type: MerchantType(m.MCC), Rows: m.Rows, Fraud: m.Fraud,
		Share: round(100*share, 2), Overall: round(100*overall, 2), Times: round(share/overall, 1), Cards: cards, Holdout: WarningShare, SQL: sqlText,
		PlanID: fmt.Sprintf("mw-%s-%d-%s", dataset, version, m.MCC)}
	w.Message = fmt.Sprintf(warningText, w.Type)
	if err := CheckWarningText(w.Message); err != nil {
		return nil, err
	}
	w.Measure = fmt.Sprintf("CEAP reads fraud rows and disputed rows per card in the next %d days of new data, warned cards against held-out cards.", WarningDays)
	w.Text = fmt.Sprintf("Warn cardholders who paid at %s: %s%% of %s payments there were fraud, %sx the overall %s%%. "+
		"%s cards were used there in the last %d days of data; half are held out at random and get no warning. The issuer's own system sends it.",
		w.Type, fmtN(w.Share, 2), fmtN(float64(m.Rows), 0), fmtN(w.Times, 1), fmtN(w.Overall, 2), fmtN(float64(cards), 0), WarningDays)
	if synthetic {
		w.Synthetic = syntheticNote
	}
	return w, nil
}

// MaskCard shows a card id as the GUI shows it: only its last two characters.
func MaskCard(id string) string {
	if len(id) <= 2 {
		return "••"
	}
	return "••" + id[len(id)-2:]
}

// LeadWith puts the top model-driven action first on the Suggested actions list and ranks the list again.
func LeadWith(actions []BusinessAction, top BusinessAction) []BusinessAction {
	out := append([]BusinessAction{top}, slices.DeleteFunc(slices.Clone(actions), func(a BusinessAction) bool { return a.ID == top.ID })...)
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

// Action is the peak push as a Suggested actions line: what, where and when, and its effect unknown until a test.
func (pp *PeakPush) Action() BusinessAction {
	peakWords(pp)
	first, last := pp.Slots[0], pp.Slots[len(pp.Slots)-1]
	return BusinessAction{ID: pp.PlanID, Lever: ActMove, Kind: KindGuidance, Title: "Warn riders before forecast traffic peaks",
		Where:  fmt.Sprintf("%d zone-hours in %d zones, %s to %s", len(pp.Slots), len(pp.Control), first.At.Format("Mon 2 Jan 2006 15:04"), last.At.Format("Mon 2 Jan 2006 15:04")),
		Effect: EffectUnknown, Who: "you, through your push route", Next: "holdout test with matched zone pairs",
		Evidence: []string{pp.Text}, Saw: []string{}, Peak: pp}
}

// Action is the merchant warning as a Suggested actions line.
func (w *RiskyMerchant) Action() BusinessAction {
	return BusinessAction{ID: w.PlanID, Lever: ActKeep, Kind: KindRoute, Title: "Warn cardholders who paid at " + w.Type,
		Where:  fmt.Sprintf("%s cards, half held out", fmtN(float64(w.Cards), 0)),
		Effect: EffectUnknown, Strength: StrengthObserved, Who: "the card issuer's own system", Next: "holdout test of warned cards against held-out cards",
		Evidence: []string{w.Text}, Saw: []string{}, Warning: w}
}
