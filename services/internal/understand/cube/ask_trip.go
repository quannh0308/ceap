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

const (
	topAnswered    = 3
	hoursPerDay    = 24
	testNeedsData  = "A test needs new data: a dataset that gets no new versions cannot report on it."
	tripSpeedLabel = " This is taxi trip speed, not road speed."
)

// grammar fills a shape's question templates from its cube.
type grammar struct {
	m        *meter
	p        Plan
	rows     float64
	hidden   []string
	enriched map[string]Enriched
	notes    *notes
	// names are the zone names and boroughs by place id, once the zone lookup is loaded.
	names map[string]zone
	// goal is the first goal the run serves, which the guidance plan checks for a conflict.
	goal string
}

// notes are what a grammar run leaves besides its questions: the data's months, which proposals count their overlap
// on, and the need check of each known source.
type notes struct {
	months []string
	checks []NeedCheck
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
		t.places, errs[2] = g.read(ctx, "place_band", []string{"place", "day_type", "extra"}, tripAskValues(g.p))
	})
	wg.Wait()
	return t, errors.Join(errs...)
}

// trip asks the trip grammar: {hour, zone} by {rides, trip speed, fare per mile, tip share}, the dated price changes
// in the data as natural experiments, and the levers no change in the data answers as tests.
func (g grammar) trip(ctx context.Context) ([]found, []string, error) {
	t, err := g.readTrip(ctx)
	if err != nil {
		return nil, nil, err
	}
	names, namesSQL, err := g.zoneNames(ctx)
	if errors.Is(err, ErrOverCap) {
		return nil, nil, err
	}
	g.names = names
	enriched, err := g.tripEnriched(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	enriched = append(enriched, g.tripByMetric(t)...)
	out := enriched
	changes, err := g.tripChanges(ctx, t)
	if err != nil {
		return nil, nil, err
	}
	out = append(out, changes...)
	gf, err := g.tripGuidance(ctx, t.places)
	if err != nil {
		return nil, nil, err
	}
	out = append(out, gf)
	withNames(out, namesSQL)
	return out, g.tripCannot(), nil
}

// tripByMetric asks each metric by hour and by place.
func (g grammar) tripByMetric(t tripCubes) []found {
	var out []found
	metrics := g.tripMetrics()
	for i := range metrics {
		if f, ok := g.tripByHour(t.hours, &metrics[i]); ok {
			out = append(out, f)
		}
		if f, ok := g.tripByPlace(t.places, &metrics[i]); ok {
			out = append(out, f)
		}
	}
	return out
}

// withNames marks the place answers with the zone lookup that named their zones.
func withNames(out []found, namesSQL string) {
	if namesSQL == "" {
		return
	}
	for i := range out {
		if strings.HasPrefix(out[i].q.ID, "place_") {
			out[i].a.SQL = append(out[i].a.SQL, namesSQL)
			out[i].q.Enrichment = []string{SourceZones}
		}
	}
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
			lever: ActPlace, verb: "hold the most rides"},
		{id: "speed", name: "trip speed", formula: "sum of " + words(p.Distance) + " over sum of duration, clean rows", unit: "mph", digits: 1,
			columns: []string{p.Distance, p.Time, p.End}, value: func(c Cell) float64 { return speed(c, p) }, lever: ActMove, verb: "are slowest", low: true},
		{id: "fare_per_mile", name: "fare per mile", formula: "sum of " + words(p.Amount) + " over sum of " + words(p.Distance) + ", clean rows", unit: "USD per mile", digits: 2,
			columns: []string{p.Amount, p.Distance}, value: func(c Cell) float64 { return c.N["s_"+p.Amount] / max(c.N["s_"+p.Distance], 1) }, lever: ActSetPrice, verb: "pay the most per mile"},
	}
	out = slices.DeleteFunc(out, func(m tripMetric) bool { return slices.Contains(m.columns, "") })
	if slices.ContainsFunc(p.Measures, func(m string) bool { return tipName.MatchString(m) }) {
		out = append(out, tripMetric{id: "tip_share", name: "tip share", formula: "sum of tips over sum of " + words(p.Amount) + ", clean rows; cash tips are not recorded",
			unit: "% of fare", digits: 1, columns: []string{"tip_amount", p.Amount}, value: func(c Cell) float64 { return c.N["s_tip"] / max(c.N["s_"+p.Amount], 1) },
			lever: ActMove, verb: "tip the most"})
	}
	return out
}

func (m *tripMetric) show(n numbers, name string, v float64) string {
	switch m.unit {
	case "% of fare":
		return pctN(n, name, v) + " of fare"
	case "rides":
		return fmtN(n.put(name, v, 0), 0) + " rides"
	}
	return fmtN(n.put(name, v, m.digits), m.digits) + " " + m.unit
}

// order sorts by the metric, the end the question asks about first.
func (m *tripMetric) order(a, b float64) int {
	if m.low {
		return cmp.Compare(a, b)
	}
	return cmp.Compare(b, a)
}

func (m *tripMetric) label() string {
	switch m.id {
	case "speed":
		return tripSpeedLabel
	case "rides":
		return " These are matched rides, not demand."
	}
	return ""
}

func weekdayCells(hours Cells) (cells []Cell, total float64) {
	for _, c := range hours.Rows {
		if len(c.Key) == 2 && c.Key[1] == "weekday" && c.N["clean_rows"] >= MinQuestionRows {
			cells = append(cells, c)
			total += c.N["rows"]
		}
	}
	return cells, total
}

func (g grammar) tripByHour(hours Cells, m *tripMetric) (found, bool) {
	order, total := weekdayCells(hours)
	if len(order) < 2 || total == 0 {
		return found{}, false
	}
	slices.SortStableFunc(order, func(a, b Cell) int { return m.order(m.value(a), m.value(b)) })
	n := newNumbers()
	var share float64
	top := order[:min(topAnswered, len(order))]
	parts := make([]string, 0, len(top))
	for i, c := range top {
		n.put(fmt.Sprintf("hour_%d", i), mustFloat(c.Key[0]), 0)
		parts = append(parts, fmt.Sprintf("%s:00 at %s", c.Key[0], m.show(n, fmt.Sprintf("v_%d", i), m.value(c))))
		share += c.N["rows"]
	}
	other := order[len(order)-1]
	n.put("hour_other", mustFloat(other.Key[0]), 0)
	text := fmt.Sprintf("The weekday hours that %s: %s. The other end is %s:00 at %s. They hold %s of weekday rides.%s",
		m.verb, strings.Join(parts, ", "), other.Key[0], m.show(n, "v_other", m.value(other)), pctN(n, "share", share/total), m.label())
	q := Question{ID: "hour_" + m.id, Text: fmt.Sprintf("Which weekday hours %s?", m.verb), Template: "trip.hour.metric",
		Slots: map[string]string{"dimension": "hour, day type", "metric": m.name, "day_type": "weekday"}, Metric: m.name, Formula: m.formula,
		Columns: m.columns, Method: MethodAggregate, Readiness: ReadyNow}
	a := Answer{Strength: StrengthObserved, SQL: []string{hours.SQL}, Numbers: n, Text: text}
	return found{q: q, a: a, lever: m.lever, support: total, share: share / total, what: pct(share/total) + " of weekday rides in the hours it names"}, true
}

// busyPlaces are the weekday places with enough rides to answer, by day, sorted by the metric.
func busyPlaces(places Cells, m *tripMetric) (busy []*place, total float64, day func(*place) float64) {
	all, total := groupPlaces(places)
	for _, pl := range all {
		if pl.rides >= MinPlaceRides && pl.day1 && pl.day.N["clean_rows"] >= MinQuestionRows {
			busy = append(busy, pl)
		}
	}
	day = func(pl *place) float64 { return m.value(pl.day) }
	if m.id == "rides" {
		day = func(pl *place) float64 { return pl.rides }
	}
	slices.SortStableFunc(busy, func(a, b *place) int { return cmp.Or(m.order(day(a), day(b)), strings.Compare(a.id, b.id)) })
	return busy, total, day
}

func (g grammar) tripByPlace(places Cells, m *tripMetric) (found, bool) {
	if g.p.Place == "" {
		return found{}, false
	}
	busy, total, day := busyPlaces(places, m)
	if len(busy) < 2 || total == 0 {
		return found{}, false
	}
	n := newNumbers()
	var share float64
	top := busy[:min(topAnswered, len(busy))]
	parts := make([]string, 0, len(top))
	for i, pl := range top {
		n.put(fmt.Sprintf("place_%d", i), mustFloat(pl.id), 0)
		parts = append(parts, fmt.Sprintf("%s at %s", g.placeOf(n, pl.id), m.show(n, fmt.Sprintf("v_%d", i), day(pl))))
		share += pl.rides
	}
	for k, v := range map[string]float64{"hour_7": 7, "hour_18": 18, "minute_59": 59, "busy": float64(len(busy)), "min_rides": MinPlaceRides} {
		n.put(k, v, 0)
	}
	scope := "by day (7:00 to 18:59)"
	if m.id == "rides" {
		scope = "on weekdays"
	}
	text := fmt.Sprintf("Of the %s %s with at least %s weekday rides, %s %s: %s. They hold %s of weekday rides.",
		fmtN(float64(len(busy)), 0), g.placesWord(), fmtN(MinPlaceRides, 0), scope, verbPlaces(m), strings.Join(parts, ", "), pctN(n, "share", share/total))
	text += g.nightOf(n, top[0], m)
	q := Question{ID: "place_" + m.id, Text: fmt.Sprintf("Which %s %s?", g.placesWord(), m.verb), Template: "trip.place.metric",
		Slots: map[string]string{"dimension": g.placeDimension(), "metric": m.name, "day_type": "weekday"}, Metric: m.name, Formula: m.formula,
		Columns: append([]string{g.p.Place}, m.columns...), Method: MethodAggregate, Readiness: ReadyNow}
	ids := make([]string, 0, len(top))
	for _, pl := range top {
		ids = append(ids, g.placeShort(pl.id))
	}
	a := Answer{Strength: StrengthObserved, SQL: []string{places.SQL}, Numbers: n, Text: text,
		Where: fmt.Sprintf("%s %s, %s of weekday rides", g.placesWord(), strings.Join(ids, ", "), pct(share/total))}
	return found{q: q, a: a, lever: m.lever, support: total, share: share / total, what: pct(share/total) + " of weekday rides in the places it names"}, true
}

// placeOf names a place: "Penn Station/Madison Sq West (Manhattan)" once the zone lookup is loaded, else its column
// and id. The id stays in the answer's SQL.
func (g grammar) placeOf(n numbers, id string) string {
	z, ok := g.names[id]
	if !ok || z.name == "" {
		return words(g.p.Place) + " " + id
	}
	text := Zone{Name: z.name, Borough: z.borough}.Label()
	putWords(n, text)
	return text
}

// placeShort names a place in a short line: its zone name, else "zone <id>" or its column and id.
func (g grammar) placeShort(id string) string {
	if z, ok := g.names[id]; ok && z.name != "" {
		return z.name
	}
	if len(g.names) > 0 {
		return "zone " + id
	}
	return words(g.p.Place) + " " + id
}

func (g grammar) placeDimension() string {
	if len(g.names) > 0 {
		return "zone"
	}
	return words(g.p.Place)
}

func (g grammar) placesWord() string { return placesWord(g.p, len(g.names) > 0) }

// nightOf compares the slowest busy place by day with the same place at night.
func (g grammar) nightOf(n numbers, slow *place, m *tripMetric) string {
	if m.id != "speed" || !slow.nite1 || slow.night.N["clean_rows"] < MinQuestionRows {
		return ""
	}
	n.put("hour_5", 5, 0)
	putWords(n, g.placeShort(slow.id))
	return fmt.Sprintf(" %s moves at %s at night (0:00 to 5:59).%s", sentence(g.placeShort(slow.id)), m.show(n, "v_night", m.value(slow.night)), tripSpeedLabel)
}

func verbPlaces(m *tripMetric) string {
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
	if p.Amount == "" || p.Distance == "" {
		fpm = Series{}
	}
	for _, ch := range FindSteps(fpm) {
		out = append(out, g.tripNatural(t.month, rides, ch, "fare per mile", "fare_per_mile", []string{p.Amount, p.Distance}))
	}
	for _, z := range p.Positive {
		share := monthly(t.month, func(c Cell) float64 { return c.N["z_"+z] / max(c.N["rows"], 1) })
		if ch, ok := FindStart(share); ok {
			out = append(out, g.tripNatural(t.month, rides, ch, words(z), z, []string{z}))
		}
	}
	fee, err := g.peakFee(ctx, t.hours)
	if err != nil {
		return nil, err
	}
	return append(out, fee...), nil
}

func putMonth(n numbers, prefix, month string) {
	n.put(prefix+"_year", mustFloat(month[:4]), 0)
	n.put(prefix+"_month", mustFloat(month[5:7]), 0)
}

// stepText is the change itself: the month a charge starts, or the step in a price from the month before.
func stepText(n numbers, ch Change, what string) (label, step string) {
	putMonth(n, "change", ch.Month)
	if ch.Kind == ChangeStart {
		n.put("step_months", StepMonths, 0)
		return fmt.Sprintf("the start of %s in %s", what, ch.Month),
			fmt.Sprintf("%s is above 0 on %s of rides in %s, against %s in the 3 months before.", sentence(what), pctN(n, "after", ch.After), ch.Month, pctN(n, "before", ch.Before))
	}
	prev := shift(ch.Month, -1)
	putMonth(n, "prev", prev)
	return fmt.Sprintf("the %s change in %s", what, ch.Month),
		fmt.Sprintf("%s went from %s in %s to %s in %s (%s).", sentence(what), money(n.put("before", ch.Before, 2)), prev,
			money(n.put("after", ch.After, 2)), ch.Month, signed(n.put("step", 100*(ch.After/ch.Before-1), 1)))
}

// readEffect words the change test: inside the band, a trend it cannot separate, or a change outside the band.
func readEffect(n numbers, e *Effect, month, label, step string) string {
	n.put("band_low", e.Band.LowPct, 1)
	n.put("band_high", e.Band.HighPct, 1)
	n.put("band_months", float64(e.Band.Months), 0)
	n.put("post_months", float64(len(e.Post)), 0)
	band := fmt.Sprintf("the noise band, %s to %s over the %s months before", signed(e.Band.LowPct), signed(e.Band.HighPct), fmtN(float64(e.Band.Months), 0))
	post := fmt.Sprintf("Rides in the %s months from %s were %s against the same months a year earlier", fmtN(float64(len(e.Post)), 0), month, signed(n.put("post", e.PostPct, 1)))
	switch e.Reading {
	case ReadInside:
		return fmt.Sprintf("%s %s, inside %s. No change in rides larger than %s found.", step, post, band, fmtN(n.put("bound", e.Band.Bound(), 1), 1)+"%")
	case ReadTrend:
		n.put("same_side", float64(e.SameSide), 0)
		return fmt.Sprintf("%s %s, outside %s. CEAP cannot separate %s from the change already under way: %s of the %s months before moved the same way.",
			step, post, band, label, fmtN(float64(e.SameSide), 0), fmtN(float64(e.PreN), 0))
	}
	return fmt.Sprintf("%s %s, outside %s. The change in rides goes with %s; the confounders below may also explain it.", step, post, band, label)
}

func (g grammar) tripNatural(month Cells, rides Series, ch Change, what, id string, columns []string) found {
	n := newNumbers()
	label, step := stepText(n, ch, what)
	q := Question{ID: "change_" + id + "_" + ch.Month, Text: fmt.Sprintf("Did rides change after %s?", label), Template: "trip.change.rides",
		Slots: map[string]string{"change": ch.Month, "column": what, "metric": "rides"}, Metric: "rides", Formula: "rides in the 4 months from the change against the same months a year earlier",
		Columns: append([]string{g.p.Time}, columns...), Method: MethodChange, Readiness: ReadyNow}
	a := Answer{Strength: StrengthEstimated, SQL: []string{month.SQL}, Numbers: n, Limits: tripConfounders()}
	var after float64
	for _, m := range rides.Months {
		if m >= ch.Month {
			after += rides.V[m]
		}
	}
	f := found{q: q, lever: ActSetPrice, support: g.rows, share: after / max(g.rows, 1), what: fmt.Sprintf("%s of rides, those from %s on", pct(after/max(g.rows, 1)), ch.Month)}
	e, ok := TestChange(rides, ch.Month)
	if !ok {
		a.Text = step + " The data holds fewer than 6 months with a year before them ahead of this change, so CEAP cannot test it."
		f.q.Readiness, a.Strength = CannotAnswer, StrengthObserved
		f.a = a
		return f
	}
	a.Band = &e.Band
	a.Text = readEffect(n, &e, ch.Month, label, step)
	f.a = a
	return f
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
func (g grammar) peakFee(ctx context.Context, hours Cells) ([]found, error) {
	var out []found
	for _, z := range g.p.Positive {
		block := weekdayOnly(hours, "z_"+z)
		if len(block) == 0 {
			continue
		}
		f, err := g.peakFeeOf(ctx, z, block, hours)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, nil
}

// shareByHour is the share of rows a charge is above zero on, by day type and hour.
func shareByHour(hours Cells, key string) map[string]map[int]float64 {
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
	return share
}

// weekdayOnly are the hours where a charge is above zero on over half of weekday rides and under half of weekend rides,
// as one block of hours or none.
func weekdayOnly(hours Cells, key string) []int {
	share := shareByHour(hours, key)
	var block []int
	for h := range hoursPerDay {
		if share["weekday"][h] <= InForceShare || share["weekend"][h] >= InForceShare {
			continue
		}
		if len(block) > 0 && block[len(block)-1] != h-1 {
			return nil
		}
		block = append(block, h)
	}
	return block
}

// inForce counts the months a charge is above zero on over half of the rows of its hours.
func inForce(rows [][]string) (months, in int, all float64) {
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		n, zs := mustFloat(r[1]), mustFloat(r[2])
		if n < MinQuestionRows {
			continue
		}
		months++
		all += n
		if zs/n > InForceShare {
			in++
		}
	}
	return months, in, all
}

func blockShare(hours Cells, first, last int) float64 {
	var block, weekday float64
	for _, c := range hours.Rows {
		if len(c.Key) == 2 && c.Key[1] == "weekday" {
			h := int(mustFloat(c.Key[0]))
			weekday += c.N["rows"]
			if h >= first && h <= last {
				block += c.N["rows"]
			}
		}
	}
	return block / max(weekday, 1)
}

func (g grammar) feeRows(ctx context.Context, z string, block []int) (sqlText string, rows [][]string, err error) {
	hs := make([]string, 0, len(block))
	for _, h := range block {
		hs = append(hs, strconv.Itoa(h))
	}
	sqlText, filter := grainSQL(g.p, "base", []string{"month"}, []Value{col("rows"), mapValue("above_zero", z, "z")})
	sqlText = strings.Replace(sqlText, "WHERE "+filter, "WHERE "+filter+" AND day_type = 'weekday' AND hour IN ("+strings.Join(hs, ", ")+")", 1)
	found, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return sqlText, nil, fmt.Errorf("read the %s hours of %s: %w", z, g.p.Dataset, err)
	}
	for _, r := range found {
		rows = append(rows, r)
	}
	return sqlText, rows, nil
}

func (g grammar) peakFeeOf(ctx context.Context, z string, block []int, hours Cells) (found, error) {
	sqlText, rows, err := g.feeRows(ctx, z, block)
	if err != nil {
		return found{}, err
	}
	months, in, all := inForce(rows)
	first, last := block[0], block[len(block)-1]
	n := newNumbers()
	for k, v := range map[string]float64{"from_hour": float64(first), "to_hour": float64(last), "minute": 59, "months": float64(months), "in_force": float64(in)} {
		n.put(k, v, 0)
	}
	hoursText := fmt.Sprintf("%d:00 to %d:59", first, last)
	q := Question{ID: "peak_fee_" + z, Text: fmt.Sprintf("Would a peak-hour fee move rides out of weekday %s?", hoursText), Template: "trip.fee.test",
		Slots: map[string]string{"hours": hoursText, "column": words(z), "day_type": "weekday"}, Metric: "rides", Formula: "rides by hour in treated and held-out zones",
		Columns: []string{g.p.Time, z}, Method: MethodTest, Readiness: NeedsTest,
		Test: &Test{Unit: "pickup zone and weekday hour", Size: "half of the busiest zones get the fee, the other half are held out", Duration: "8 weeks, weekdays " + hoursText,
			Who: "the regulator sets fares; an operator cannot"}}
	text := fmt.Sprintf("%s is above 0 on weekday rides %s and not at the same weekend hours. It is in force in %s of %s months.",
		sentence(words(z)), hoursText, fmtN(float64(in), 0), fmtN(float64(months), 0))
	if in == months {
		text += " The charge is in force the whole range, so the data holds no change of it to test. Effect unknown, needs a test."
	}
	a := Answer{Strength: StrengthObserved, SQL: []string{sqlText, hours.SQL}, Numbers: n, Text: text, Limits: []string{testNeedsData, tripConfounders()[1]}}
	share := blockShare(hours, first, last)
	return found{q: q, a: a, lever: ActSetPrice, support: all, share: share, what: fmt.Sprintf("%s of weekday rides in %s", pct(share), hoursText)}, nil
}

// tripGuidance is the guidance test of 46d: a lever the operator holds that no data can answer before it runs.
func (g grammar) tripGuidance(ctx context.Context, places Cells) (found, error) {
	all, total := groupPlaces(places)
	var top float64
	for _, pl := range all[:min(TopPlaces, len(all))] {
		top += pl.rides
	}
	q := Question{ID: "guidance_test", Text: fmt.Sprintf("Does \"busy here now\" guidance raise rides in the %s it treats?", g.placesWord()),
		Template: "trip.guidance.test", Slots: map[string]string{"dimension": g.placeDimension(), "metric": "rides per hour"}, Metric: "rides per hour",
		Formula: "rides per hour in treated zones against matched held-out zones", Columns: []string{g.p.Place, g.p.Time}, Method: MethodTest, Readiness: NeedsTest,
		Test: &Test{Unit: "matched pair of pickup zones", Size: "pairs among the " + strconv.Itoa(TopPlaces) + " busiest zones, one of each pair treated", Duration: "4 weeks", Who: "the operator"}}
	n := newNumbers()
	n.put("top", TopPlaces, 0)
	a := Answer{Strength: StrengthObserved, Numbers: n, SQL: []string{places.SQL}, Limits: []string{testNeedsData}, Where: g.busiestWhere(all, total),
		Text: fmt.Sprintf("No guidance ran in this data, so it holds no answer. A test on the %s busiest %s needs new versions of the data to report.", fmtN(TopPlaces, 0), g.placesWord())}
	f := found{q: q, a: a, lever: ActMove, support: total, share: top / max(total, 1), what: fmt.Sprintf("%s of weekday rides in the %d busiest places", pct(top/max(total, 1)), TopPlaces),
		needs: []need{{SourceNeighbours, NeedsTest}}}
	f.q.Enrichment = []string{SourceNeighbours}
	e, ok := g.ready(SourceNeighbours)
	if !ok {
		f.q.Readiness = NeedsEnrichment
		f.a.Text += " Matched pairs need the zone neighbour table, so that two zones that touch never land in the same pair."
		return f, nil
	}
	far, pairs := notTouching(all[:min(TopPlaces, len(all))], e)
	n.put("far", float64(far), 0)
	n.put("pairs", float64(pairs), 0)
	n.put("touching", float64(len(e.Pairs)), 0)
	n.put("zones", float64(e.Zones), 0)
	f.q.Test.Size = fmt.Sprintf("pairs from the %d of %d pairs of the %d busiest zones that do not touch, one of each pair treated", far, pairs, TopPlaces)
	f.a.Text += fmt.Sprintf(" The zone neighbour table holds %s pairs of touching zones among %s zones. Of the %s pairs of the %s busiest zones, %s do not touch, so riders of a treated zone are less likely to cross into its pair.",
		fmtN(float64(len(e.Pairs)), 0), fmtN(float64(e.Zones), 0), fmtN(float64(pairs), 0), fmtN(TopPlaces, 0), fmtN(float64(far), 0))
	gd, err := g.guidancePlan(ctx, e, g.goal)
	if err != nil {
		if errors.Is(err, ErrOverCap) {
			return f, err
		}
		f.a.Limits = append(f.a.Limits, "The guidance plan could not be read from the cube: "+err.Error())
		return f, nil
	}
	f.guidance = gd
	return f, nil
}

// busiestWhere names the places that hold the most weekday rides and their share, for the action that sends "busy".
func (g grammar) busiestWhere(all []*place, total float64) string {
	if len(all) == 0 || total == 0 {
		return ""
	}
	var share float64
	ids := make([]string, 0, topAnswered)
	for _, pl := range all[:min(topAnswered, len(all))] {
		ids = append(ids, g.placeShort(pl.id))
		share += pl.rides
	}
	return fmt.Sprintf("%s %s, %s of weekday rides", g.placesWord(), strings.Join(ids, ", "), pct(share/total))
}

// tripCannot says plainly what this trip data cannot answer and why.
func (g grammar) tripCannot() []string {
	out := []string{
		"No rider id: CEAP cannot follow a rider across trips.",
		"No request data: CEAP cannot see wait times or rides nobody took.",
	}
	if g.p.End == "" || !slices.ContainsFunc(g.p.Rules, func(r clean.Rule) bool { return r.Column == clean.Speed }) {
		out = append(out, "No end time: CEAP cannot measure trip speed.")
	}
	return out
}
