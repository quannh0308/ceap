package cube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

// grammar fills a shape's question templates from its cube.
type grammar struct {
	m      *meter
	p      Plan
	rows   float64
	hidden []string
}

func (g grammar) read(ctx context.Context, grain string, keys []string, values []Value) (Cells, error) {
	return readGrain(ctx, g.m, g.p, grain, keys, values)
}

func tripAskValues(p Plan) []Value {
	out := tripValues(p)
	for _, m := range p.Measures {
		if tipName.MatchString(m) {
			out = append(out, mapValue("sums", m, "s_tip"))
		}
	}
	for _, z := range p.Positive {
		out = append(out, mapValue("above_zero", z, "z_"+z))
	}
	return out
}

type tripCubes struct {
	month, hours, places Cells
}

func (g grammar) readTrip(ctx context.Context) (tripCubes, error) {
	var t tripCubes
	errs := make([]error, 3)
	var wg sync.WaitGroup
	wg.Go(func() { t.month, errs[0] = g.read(ctx, "month", []string{"month"}, tripAskValues(g.p)) })
	wg.Go(func() { t.hours, errs[1] = g.read(ctx, "hour_day", []string{"hour", "day_type"}, tripAskValues(g.p)) })
	wg.Go(func() {
		t.places, errs[2] = g.read(ctx, "place_band", []string{"place", "day_type", "extra"}, tripValues(g.p))
	})
	wg.Wait()
	return t, errors.Join(errs...)
}

// trip asks the trip grammar: {hour, zone, month} by {rides, trip speed, fare per mile, tip share}, the dated
// price changes in the data as natural experiments, and the levers no change in the data answers as tests.
func (g grammar) trip(ctx context.Context) ([]found, []string, error) {
	t, err := g.readTrip(ctx)
	if err != nil {
		return nil, nil, err
	}
	var out []found
	for _, metric := range g.tripMetrics() {
		if f, ok := g.tripByHour(t.hours, metric); ok {
			out = append(out, f)
		}
		if f, ok := g.tripByPlace(t.places, metric); ok {
			out = append(out, f)
		}
	}
	changes, err := g.tripChanges(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	out = append(out, changes...)
	out = append(out, g.tripGuidance(t.places))
	return out, g.tripCannot(), nil
}

// tripMetric is one metric of the trip grammar: its name, formula, the columns it reads and its value on a cell.
type tripMetric struct {
	id, name, formula, unit string
	columns                 []string
	digits                  int
	value                   func(Cell) float64
	lever                   string
	verb                    string
	low                     bool
}

func (g grammar) tripMetrics() []tripMetric {
	p := g.p
	out := []tripMetric{
		{id: "rides", name: "rides", formula: "count of rows", unit: "rides", columns: []string{p.Time}, value: func(c Cell) float64 { return c.N["rows"] },
			lever: ActPlace, verb: "hold the most"},
		{id: "speed", name: "trip speed", formula: "sum of " + words(p.Distance) + " over sum of duration, clean rows", unit: "mph", digits: 1,
			columns: []string{p.Distance, p.Time, p.End}, value: func(c Cell) float64 { return speed(c, p) }, lever: ActMove, verb: "are slowest", low: true},
		{id: "fare_per_mile", name: "fare per mile", formula: "sum of " + words(p.Amount) + " over sum of " + words(p.Distance) + ", clean rows", unit: "USD per mile", digits: 2,
			columns: []string{p.Amount, p.Distance}, value: func(c Cell) float64 { return c.N["s_"+p.Amount] / max(c.N["s_"+p.Distance], 1) }, lever: ActSetPrice, verb: "pay the most per mile"},
	}
	if slices.ContainsFunc(p.Measures, func(m string) bool { return tipName.MatchString(m) }) {
		out = append(out, tripMetric{id: "tip_share", name: "tip share", formula: "sum of tips over sum of " + words(p.Amount) + ", clean rows; cash tips are not recorded",
			unit: "% of fare", digits: 1, columns: []string{"tip_amount", p.Amount}, value: func(c Cell) float64 { return c.N["s_tip"] / max(c.N["s_"+p.Amount], 1) },
			lever: ActMove, verb: "tip the most"})
	}
	return out
}

func (m tripMetric) show(n numbers, name string, v float64) string {
	if m.unit == "% of fare" {
		return pctN(n, name, v) + " of fare"
	}
	if m.unit == "rides" {
		return fmtN(n.put(name, v, 0), 0) + " rides"
	}
	return fmtN(n.put(name, v, m.digits), m.digits) + " " + m.unit
}

func (g grammar) tripByHour(hours Cells, m tripMetric) (found, bool) {
	var weekday []Cell
	var total float64
	for _, c := range hours.Rows {
		if len(c.Key) == 2 && c.Key[1] == "weekday" && c.N["clean_rows"] >= MinQuestionRows {
			weekday = append(weekday, c)
			total += c.N["rows"]
		}
	}
	if len(weekday) < 2 || total == 0 {
		return found{}, false
	}
	order := slices.Clone(weekday)
	slices.SortStableFunc(order, func(a, b Cell) int {
		if m.low {
			return cmp.Compare(m.value(a), m.value(b))
		}
		return cmp.Compare(m.value(b), m.value(a))
	})
	top := order[:min(3, len(order))]
	n := newNumbers()
	var share float64
	parts := make([]string, 0, len(top))
	for i, c := range top {
		h, _ := strconv.Atoi(c.Key[0])
		n.put(fmt.Sprintf("hour_%d", i), float64(h), 0)
		parts = append(parts, fmt.Sprintf("%s:00 at %s", c.Key[0], m.show(n, fmt.Sprintf("v_%d", i), m.value(c))))
		share += c.N["rows"]
	}
	other := order[len(order)-1]
	ho, _ := strconv.Atoi(other.Key[0])
	n.put("hour_other", float64(ho), 0)
	text := fmt.Sprintf("The weekday hours that %s: %s. The other end is %s:00 at %s. They hold %s of weekday rides.",
		m.verb, strings.Join(parts, ", "), other.Key[0], m.show(n, "v_other", m.value(other)), pctN(n, "share", share/total))
	if m.id == "speed" {
		text += " This is taxi trip speed, not road speed."
	}
	if m.id == "rides" {
		text += " These are matched rides, not demand."
	}
	q := Question{ID: "hour_" + m.id, Text: fmt.Sprintf("Which weekday hours %s?", m.verb), Template: "trip.hour.metric",
		Slots: map[string]string{"dimension": "hour, day type", "metric": m.name, "day_type": "weekday"}, Metric: m.name, Formula: m.formula,
		Columns: m.columns, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{hours.SQL}, Numbers: n, Text: text}
	return found{q: q, a: a, lever: m.lever, support: total, share: share / total, what: fmt.Sprintf("%s of weekday rides in the hours it names", pct(share/total))}, true
}

func (g grammar) tripByPlace(places Cells, m tripMetric) (found, bool) {
	if g.p.Place == "" || slices.Contains(g.hidden, g.p.Place) {
		return found{}, false
	}
	all, total := groupPlaces(places)
	var busy []*place
	for _, pl := range all {
		if pl.rides >= MinPlaceRides && pl.day1 && pl.day.N["clean_rows"] >= MinQuestionRows {
			busy = append(busy, pl)
		}
	}
	if len(busy) < 2 || total == 0 {
		return found{}, false
	}
	day := func(pl *place) float64 { return m.value(pl.day) }
	if m.id == "rides" {
		day = func(pl *place) float64 { return pl.rides }
	}
	slices.SortStableFunc(busy, func(a, b *place) int {
		if m.low {
			return cmp.Or(cmp.Compare(day(a), day(b)), strings.Compare(a.id, b.id))
		}
		return cmp.Or(cmp.Compare(day(b), day(a)), strings.Compare(a.id, b.id))
	})
	top := busy[:min(3, len(busy))]
	n := newNumbers()
	var share float64
	parts := make([]string, 0, len(top))
	for i, pl := range top {
		id, err := strconv.ParseFloat(pl.id, 64)
		if err == nil {
			n.put(fmt.Sprintf("place_%d", i), id, 0)
		}
		parts = append(parts, fmt.Sprintf("%s %s at %s", words(g.p.Place), pl.id, m.show(n, fmt.Sprintf("v_%d", i), day(pl))))
		share += pl.rides
	}
	scope := "by day (7:00 to 18:59)"
	if m.id == "rides" {
		scope = "on weekdays"
	}
	n.put("hour_7", 7, 0)
	n.put("hour_18", 18, 0)
	n.put("minute_59", 59, 0)
	n.put("busy", float64(len(busy)), 0)
	n.put("min_rides", MinPlaceRides, 0)
	text := fmt.Sprintf("Of the %s %s values with at least %s weekday rides, %s %s: %s. They hold %s of weekday rides.",
		fmtN(float64(len(busy)), 0), words(g.p.Place), fmtN(MinPlaceRides, 0), scope, verbPlaces(m), strings.Join(parts, ", "), pctN(n, "share", share/total))
	if m.id == "speed" {
		slow := top[0]
		if slow.nite1 && slow.night.N["clean_rows"] >= MinQuestionRows {
			n.put("hour_5", 5, 0)
			n.put("hour_0", 0, 0)
			text += fmt.Sprintf(" %s %s moves at %s at night (0:00 to 5:59). This is taxi trip speed, not road speed.", sentence(words(g.p.Place)), slow.id, m.show(n, "v_night", m.value(slow.night)))
		}
	}
	q := Question{ID: "place_" + m.id, Text: fmt.Sprintf("Which %s values %s?", words(g.p.Place), m.verb), Template: "trip.place.metric",
		Slots: map[string]string{"dimension": words(g.p.Place), "metric": m.name, "day_type": "weekday"}, Metric: m.name, Formula: m.formula,
		Columns: append([]string{g.p.Place}, m.columns...), Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{places.SQL}, Numbers: n, Text: text}
	lever := m.lever
	if m.id == "rides" {
		lever = ActPlace
	}
	return found{q: q, a: a, lever: lever, support: total, share: share / total, what: fmt.Sprintf("%s of weekday rides in the places it names", pct(share/total))}, true
}

func verbPlaces(m tripMetric) string {
	if m.id == "rides" {
		return "the busiest are"
	}
	return "these " + m.verb
}

// tripChanges finds the dated price changes in fare per mile and the charges that start in the data, and tests each
// as a natural experiment on rides; a charge in force by hour over the whole range is a lever only a test can answer.
func (g grammar) tripChanges(ctx context.Context, t tripCubes) ([]found, error) {
	p := g.p
	rides := monthly(t.month, func(c Cell) float64 { return c.N["rows"] })
	fpm := monthly(t.month, func(c Cell) float64 { return c.N["s_"+p.Amount] / max(c.N["s_"+p.Distance], 1) })
	var out []found
	for _, ch := range FindSteps(fpm) {
		out = append(out, g.tripNatural(t.month, rides, ch, "fare per mile", "fare_per_mile", []string{p.Amount, p.Distance}))
	}
	for _, z := range p.Positive {
		share := monthly(t.month, func(c Cell) float64 { return c.N["z_"+z] / max(c.N["rows"], 1) })
		if ch, ok := FindStart(share); ok {
			out = append(out, g.tripNatural(t.month, rides, ch, words(z), z, []string{z}))
		}
	}
	fee, err := g.peakFee(ctx, t.hours, rides)
	if err != nil {
		return nil, err
	}
	return append(out, fee...), nil
}

func (g grammar) tripNatural(month Cells, rides Series, ch Change, what, id string, columns []string) found {
	n := newNumbers()
	y, _ := strconv.Atoi(ch.Month[:4])
	mo, _ := strconv.Atoi(ch.Month[5:7])
	n.put("change_year", float64(y), 0)
	n.put("change_month", float64(mo), 0)
	label := fmt.Sprintf("the %s change in %s", what, ch.Month)
	var step string
	if ch.Kind == ChangeStart {
		label = fmt.Sprintf("the start of %s in %s", what, ch.Month)
		n.put("step_months", StepMonths, 0)
		step = fmt.Sprintf("%s is above 0 on %s of rides in %s, against %s in the 3 months before.", sentence(what), pctN(n, "after", ch.After), ch.Month, pctN(n, "before", ch.Before))
	} else {
		py, _ := strconv.Atoi(shift(ch.Month, -1)[:4])
		pm, _ := strconv.Atoi(shift(ch.Month, -1)[5:7])
		n.put("prev_year", float64(py), 0)
		n.put("prev_month", float64(pm), 0)
		step = fmt.Sprintf("%s went from %s in %s to %s in %s (%s).", sentence(what), money(n.put("before", ch.Before, 2)), shift(ch.Month, -1),
			money(n.put("after", ch.After, 2)), ch.Month, signed(n.put("step", 100*(ch.After/ch.Before-1), 1)))
	}
	q := Question{ID: "change_" + id + "_" + ch.Month, Text: fmt.Sprintf("Did rides change after %s?", label), Template: "trip.change.rides",
		Slots: map[string]string{"change": ch.Month, "column": what, "metric": "rides"}, Metric: "rides", Formula: "rides in the 4 months from the change against the same months a year earlier",
		Columns: append([]string{g.p.Time}, columns...), Method: MethodChange, Readiness: ReadyNow}
	a := Answer{Strength: StrengthEstimated, SQL: []string{month.SQL}, Numbers: n, Limits: tripConfounders()}
	e, ok := TestChange(rides, ch.Month)
	if !ok {
		a.Text = step + " The data holds fewer than 6 months with a year before them ahead of this change, so CEAP cannot test it."
		q.Readiness, a.Strength = CannotAnswer, StrengthObserved
		return found{q: q, a: a, lever: ActSetPrice, support: g.rows, share: 0.1, what: "the months around one change"}
	}
	a.Band = &e.Band
	n.put("band_low", e.Band.LowPct, 1)
	n.put("band_high", e.Band.HighPct, 1)
	n.put("band_months", float64(e.Band.Months), 0)
	n.put("post_months", float64(len(e.Post)), 0)
	band := fmt.Sprintf("the noise band, %s to %s over the %s months before", signed(e.Band.LowPct), signed(e.Band.HighPct), fmtN(float64(e.Band.Months), 0))
	post := fmt.Sprintf("Rides in the %s months from %s were %s against the same months a year earlier", fmtN(float64(len(e.Post)), 0), ch.Month, signed(n.put("post", e.PostPct, 1)))
	switch e.Reading {
	case ReadInside:
		a.Text = fmt.Sprintf("%s %s, inside %s. No change in rides larger than %s found.", step, post, band, fmtN(n.put("bound", e.Band.Bound(), 1), 1)+"%")
	case ReadTrend:
		n.put("same_side", float64(e.SameSide), 0)
		a.Text = fmt.Sprintf("%s %s, outside %s. CEAP cannot separate %s from the change already under way: %s of the %s months before moved the same way.",
			step, post, band, label, fmtN(float64(e.SameSide), 0), fmtN(float64(e.PreN), 0))
	default:
		a.Text = fmt.Sprintf("%s %s, outside %s. The change in rides goes with %s; the confounders below may also explain it.", step, post, band, label)
	}
	after := 0.0
	for _, m := range rides.Months {
		if m >= ch.Month {
			after += rides.V[m]
		}
	}
	return found{q: q, a: a, lever: ActSetPrice, support: g.rows, share: after / max(g.rows, 1), what: fmt.Sprintf("%s of rides, those from %s on", pct(after/max(g.rows, 1)), ch.Month)}
}

func tripConfounders() []string {
	return []string{
		"The trend in the year before: the band holds it, but a strong trend can hide a change or fake one.",
		"Fixed vehicle supply: ride counts that hold after a price rise can come from a capped number of cabs, not from riders who do not care about price.",
		"Other events in the same months that this data does not hold, such as storms, holidays or app ride services.",
	}
}

// peakFee finds a charge that is above zero on weekday hours but not on the same weekend hours, and reads whether it
// is in force in every month: such a charge is no natural experiment, so a peak fee needs a test.
func (g grammar) peakFee(ctx context.Context, hours Cells, rides Series) ([]found, error) {
	var out []found
	for _, z := range g.p.Positive {
		block := weekdayOnly(hours, "z_"+z)
		if len(block) == 0 {
			continue
		}
		f, err := g.peakFeeOf(ctx, z, block, hours, rides)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// weekdayOnly are the hours where a charge is above zero on over half of weekday rides and under half of weekend rides,
// as one block of hours or none.
func weekdayOnly(hours Cells, key string) []int {
	share := map[string]map[int]float64{}
	for _, c := range hours.Rows {
		if len(c.Key) != 2 || c.N["rows"] < MinQuestionRows {
			continue
		}
		h, err := strconv.Atoi(c.Key[0])
		if err != nil {
			continue
		}
		if share[c.Key[1]] == nil {
			share[c.Key[1]] = map[int]float64{}
		}
		share[c.Key[1]][h] = c.N[key] / c.N["rows"]
	}
	var block []int
	for h := range 24 {
		if share["weekday"][h] > InForceShare && share["weekend"][h] < InForceShare {
			if len(block) > 0 && block[len(block)-1] != h-1 {
				return nil
			}
			block = append(block, h)
		}
	}
	return block
}

func (g grammar) peakFeeOf(ctx context.Context, z string, block []int, hours Cells, rides Series) (found, error) {
	hs := make([]string, 0, len(block))
	for _, h := range block {
		hs = append(hs, strconv.Itoa(h))
	}
	values := []Value{col("rows"), mapValue("above_zero", z, "z")}
	sqlText, filter := grainSQL(g.p, "base", []string{"month"}, values)
	sqlText = strings.Replace(sqlText, "WHERE "+filter, "WHERE "+filter+" AND day_type = 'weekday' AND hour IN ("+strings.Join(hs, ", ")+")", 1)
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return found{}, fmt.Errorf("read the %s hours of %s: %w", z, g.p.Dataset, err)
	}
	months, in := 0, 0
	var held, all float64
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		n, _ := strconv.ParseFloat(r[1], 64)
		zs, _ := strconv.ParseFloat(r[2], 64)
		if n < MinQuestionRows {
			continue
		}
		months++
		held, all = held+zs, all+n
		if zs/n > InForceShare {
			in++
		}
	}
	first, last := block[0], block[len(block)-1]
	n := newNumbers()
	n.put("from_hour", float64(first), 0)
	n.put("to_hour", float64(last), 0)
	n.put("minute", 59, 0)
	n.put("months", float64(months), 0)
	n.put("in_force", float64(in), 0)
	hoursText := fmt.Sprintf("%d:00 to %d:59", first, last)
	var blockRides, weekday float64
	for _, c := range hours.Rows {
		if len(c.Key) == 2 && c.Key[1] == "weekday" {
			h, _ := strconv.Atoi(c.Key[0])
			weekday += c.N["rows"]
			if h >= first && h <= last {
				blockRides += c.N["rows"]
			}
		}
	}
	q := Question{ID: "peak_fee_" + z, Text: fmt.Sprintf("Would a peak-hour fee move rides out of weekday %s?", hoursText), Template: "trip.fee.test",
		Slots: map[string]string{"hours": hoursText, "column": words(z), "day_type": "weekday"}, Metric: "rides", Formula: "rides by hour in treated and held-out zones",
		Columns: []string{g.p.Time, z}, Method: MethodTest, Readiness: NeedsTest,
		Test: &Test{Unit: "pickup zone and weekday hour", Size: "half of the busiest zones get the fee, the other half are held out", Duration: "8 weeks, weekdays " + hoursText,
			Who: "the regulator sets fares; an operator cannot"}}
	text := fmt.Sprintf("%s is above 0 on weekday rides %s and not at the same weekend hours: a charge for these hours. It is in force in %s of %s months, so the data holds no change of it to test.",
		sentence(words(z)), hoursText, fmtN(float64(in), 0), fmtN(float64(months), 0))
	if in < months {
		text = fmt.Sprintf("%s is above 0 on weekday rides %s and not at the same weekend hours. It is in force in %s of %s months.",
			sentence(words(z)), hoursText, fmtN(float64(in), 0), fmtN(float64(months), 0))
	} else {
		text += " The charge is in force the whole range. Effect unknown, needs a test."
	}
	a := Answer{Strength: StrengthObserved, SQL: []string{sqlText, hours.SQL}, Numbers: n, Text: text,
		Limits: []string{"A test needs new data: a dataset that gets no new versions cannot report on it.", tripConfounders()[1]}}
	return found{q: q, a: a, lever: ActSetPrice, support: all, share: blockRides / max(weekday, 1),
		what: fmt.Sprintf("%s of weekday rides in %s", pct(blockRides/max(weekday, 1)), hoursText)}, nil
}

// tripGuidance is the guidance test of 46d: a lever the operator holds that no data can answer before it runs.
func (g grammar) tripGuidance(places Cells) found {
	all, total := groupPlaces(places)
	var top float64
	for _, pl := range all[:min(TopPlaces, len(all))] {
		top += pl.rides
	}
	q := Question{ID: "guidance_test", Text: fmt.Sprintf("Does \"busy here now\" guidance raise rides in the %s it treats?", words(g.p.Place)+" values"),
		Template: "trip.guidance.test", Slots: map[string]string{"dimension": words(g.p.Place), "metric": "rides per hour"}, Metric: "rides per hour",
		Formula: "rides per hour in treated zones against matched held-out zones", Columns: []string{g.p.Place, g.p.Time}, Method: MethodTest, Readiness: NeedsTest,
		Test: &Test{Unit: "matched pair of pickup zones", Size: "pairs among the " + strconv.Itoa(TopPlaces) + " busiest zones, one of each pair treated", Duration: "4 weeks", Who: "the operator"}}
	n := newNumbers()
	n.put("top", TopPlaces, 0)
	a := Answer{Strength: StrengthObserved, Numbers: n, SQL: []string{places.SQL},
		Text:   fmt.Sprintf("No guidance ran in this data, so it holds no answer. A test on the %s busiest %s values needs new versions of the data to report.", fmtN(TopPlaces, 0), words(g.p.Place)),
		Limits: []string{"A test needs new data: a dataset that gets no new versions cannot report on it."}}
	return found{q: q, a: a, lever: ActMove, support: total, share: top / max(total, 1), what: fmt.Sprintf("%s of weekday rides in the %d busiest places", pct(top/max(total, 1)), TopPlaces)}
}

// tripCannot says plainly what this trip data cannot answer and why.
func (g grammar) tripCannot() []string {
	out := []string{
		"No rider id: CEAP cannot follow a rider across trips.",
		"No request data: CEAP cannot see wait times or rides nobody took.",
		"Lost rides to app ride services need the for-hire trip records (2015 to 2016 only), an enrichment not loaded yet.",
	}
	if g.p.End == "" || !slices.ContainsFunc(g.p.Rules, func(r clean.Rule) bool { return r.Column == clean.Speed }) {
		out = append(out, "No end time: CEAP cannot measure trip speed.")
	}
	return out
}
