package cube

import (
	"cmp"
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"slices"
	"strconv"
	"strings"
	"time"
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
