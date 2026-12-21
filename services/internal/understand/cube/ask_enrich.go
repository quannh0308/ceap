package cube

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	// RainMM and SnowMM are the day classes the weather question compares with dry days.
	RainMM = 10
	SnowMM = 25
	// MinClassDays is the fewest days a weather class needs before the engine reads it.
	MinClassDays = 5
	// ForHireStart and HighVolumeStart are the first months of the TLC for-hire records, read on the TLC page on
	// 2026-12-18.
	ForHireStart    = "2015-01"
	HighVolumeStart = "2019-02"
	weatherStation  = "USW00094728"
	pairZones       = 15
)

// ready is the loaded state of a source, when the joins may read it.
func (g grammar) ready(id string) (Enriched, bool) {
	e, ok := g.enriched[id]
	return e, ok && e.Ready()
}

// enrichTable is the Athena table a loaded source's dataset lives in.
func enrichTable(e Enriched) string { return fmt.Sprintf("%q", "ds_"+e.Dataset) }

// joinColumn is the source column the join reads for a role, quoted.
func joinColumn(e Enriched, role string) string { return fmt.Sprintf("%q", e.Source.Join[role]) }

// placeKey reads a zone id column as the cube writes a place: a whole number as text.
func placeKey(column string) string { return "CAST(CAST(" + column + " AS bigint) AS varchar)" }

// cubeCTE is a grain query without its order, to join in a WITH.
func cubeCTE(p Plan, grain string, keys []string, values []Value) string {
	sqlText, _ := grainSQL(p, grain, keys, values)
	if i := strings.LastIndex(sqlText, " ORDER BY "); i > 0 {
		sqlText = sqlText[:i]
	}
	return sqlText
}

// joinFailed leaves a question unanswered when the join on its loaded source fails, and says why.
func joinFailed(f *found, err error) {
	f.q.Readiness = NeedsEnrichment
	f.a.Limits = append(f.a.Limits, "The join on the loaded source failed, so this stays unanswered: "+err.Error())
}

// tripEnriched asks the questions an outside source answers and runs the need check of each known source.
func (g grammar) tripEnriched(ctx context.Context, t tripCubes) ([]found, error) {
	g.notes.months = monthKeys(t.month)
	var out []found
	if g.p.Distance == "" {
		return out, nil
	}
	for _, ask := range []func(context.Context, tripCubes) (found, bool, error){g.tripWeather, g.tripHoliday, g.tripBorough, g.tripForHire} {
		f, ok, err := ask(ctx, t)
		if errors.Is(err, ErrOverCap) {
			return nil, err
		}
		if ok {
			out = append(out, f)
		}
	}
	check, err := g.pointZoneCheck(ctx)
	if err != nil {
		return nil, err
	}
	g.notes.checks = append(g.notes.checks, check, g.forHireCheck())
	return out, nil
}

func monthKeys(month Cells) []string {
	var out []string
	for _, c := range month.Rows {
		if len(c.Key) > 0 && len(c.Key[0]) == 7 {
			out = append(out, c.Key[0])
		}
	}
	slices.Sort(out)
	return out
}

// dayCell is one calendar day of the cube with its weather.
type dayCell struct {
	day, dayType, month string
	rides, speed        float64
	prcp, snow          float64
}

func weatherSQL(p Plan, e Enriched) string {
	s := e.Source
	from, to := strings.ReplaceAll(s.From, "-", ""), strings.ReplaceAll(s.To, "-", "")
	w := fmt.Sprintf(`SELECT date_format(date_parse(CAST("date" AS varchar), '%%Y%%m%%d'), '%%Y-%%m-%%d') AS day, `+
		`max(IF(element = 'PRCP', data_value)) / 10.0 AS prcp_mm, coalesce(max(IF(element = 'SNOW', data_value)), 0) AS snow_mm `+
		`FROM %s WHERE _dataset_version = %d AND id = %s AND element IN ('PRCP', 'SNOW') AND "date" BETWEEN %s AND %s AND coalesce(q_flag, '') = '' GROUP BY 1`,
		enrichTable(e), e.Version, lit(weatherStation), from, to)
	c := cubeCTE(p, "day", []string{"day", "day_type"}, []Value{col("rows"), col("clean_rows"), mapValue("sums", p.Distance, "s_d"), mapValue("sums", "_duration", "s_t")})
	return fmt.Sprintf(`WITH w AS (%s), c AS (%s) SELECT c.day, c.day_type, c."rows", c."clean_rows", c."s_d", c."s_t", w.prcp_mm, w.snow_mm FROM c JOIN w ON c.day = w.day ORDER BY c.day`, w, c)
}

func readDays(rows [][]string) []dayCell {
	out := make([]dayCell, 0, len(rows))
	for _, r := range rows {
		if len(r) < 8 || len(r[0]) != 10 || r[6] == "" {
			continue
		}
		d := dayCell{day: r[0], dayType: r[1], month: r[0][:7], rides: mustFloat(r[2]), prcp: mustFloat(r[6]), snow: mustFloat(r[7])}
		if t := mustFloat(r[5]); t > 0 {
			d.speed = mustFloat(r[4]) * secondsPerHour / t
		}
		out = append(out, d)
	}
	return out
}

// weatherClass reads a day as snow, rain, dry or neither.
func weatherClass(d dayCell) string {
	switch {
	case d.snow >= SnowMM:
		return "snow"
	case d.prcp >= RainMM:
		return "rain"
	case d.prcp == 0 && d.snow == 0:
		return "dry"
	}
	return ""
}

// classEffect is the mean change of rides and trip speed on the weekdays of one class, each against the dry weekdays
// of its own month, so the season is held fixed.
type classEffect struct {
	days         int
	rides, speed float64
}

func weatherEffects(days []dayCell) map[string]classEffect {
	base := dryBase(days)
	sums := map[string]*classEffect{}
	for _, d := range days {
		c := weatherClass(d)
		b := base[d.month]
		if d.dayType != "weekday" || (c != "rain" && c != "snow") || b == nil || b.n < 2 {
			continue
		}
		e := sums[c]
		if e == nil {
			e = &classEffect{}
			sums[c] = e
		}
		e.days++
		e.rides += d.rides/(b.rides/b.n) - 1
		e.speed += d.speed/(b.speed/b.n) - 1
	}
	out := map[string]classEffect{}
	for c, e := range sums {
		out[c] = classEffect{days: e.days, rides: e.rides / float64(e.days), speed: e.speed / float64(e.days)}
	}
	return out
}

// dryDays are the sums over the dry weekdays of one month.
type dryDays struct{ rides, speed, n float64 }

func dryBase(days []dayCell) map[string]*dryDays {
	base := map[string]*dryDays{}
	for _, d := range days {
		if d.dayType != "weekday" || weatherClass(d) != "dry" || d.rides <= 0 {
			continue
		}
		b := base[d.month]
		if b == nil {
			b = &dryDays{}
			base[d.month] = b
		}
		b.rides += d.rides
		b.speed += d.speed
		b.n++
	}
	return base
}

func (g grammar) tripWeather(ctx context.Context, _ tripCubes) (found, bool, error) {
	q := Question{ID: "weather_rides", Text: "Do rides and trip speed change on rain and snow days?", Template: "trip.weather.day",
		Slots: map[string]string{"dimension": "day, weather", "metric": "rides, trip speed", "day_type": "weekday"}, Metric: "rides and trip speed",
		Formula: "rides and trip speed on each rain or snow weekday against the dry weekdays of the same month", Columns: []string{g.p.Time, g.p.Distance},
		Enrichment: []string{SourceWeather}, Method: MethodAggregate, Readiness: NeedsEnrichment}
	f := found{q: q, lever: ActMove, support: g.rows, share: 1, what: "every weekday ride, by the weather of its day", needs: []need{{SourceWeather, ReadyNow}}}
	f.a = Answer{Strength: StrengthObserved, Numbers: newNumbers(), Text: "The data holds no weather. The Central Park daily weather would answer this."}
	e, ok := g.ready(SourceWeather)
	if !ok {
		return f, true, nil
	}
	sqlText := weatherSQL(g.p, e)
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		err = joined(&f, err)
		return f, err == nil, err
	}
	days := readDays(toStrings(rows))
	if len(days) == 0 {
		joinFailed(&f, errors.New("no day of the cube joined the weather; a cube built before the day grain needs Build again"))
		return f, true, nil
	}
	f.a.SQL, f.q.Readiness = []string{sqlText}, ReadyNow
	joinedDays := len(days)
	h, held := g.ready(SourceHolidays)
	if held {
		days = withoutHolidays(days, h.Holidays)
		f.q.Enrichment = append(f.q.Enrichment, SourceHolidays)
	}
	weatherText(&f.a, days, joinedDays)
	if held && len(f.a.Limits) > 1 {
		f.a.Limits[1] = fmt.Sprintf("The same month is held fixed and the %s federal holidays are left out, but a wet day can still differ in other ways, such as a storm warning.",
			fmtN(numbers(f.a.Numbers).put("holidays", float64(len(h.Holidays)), 0), 0))
	}
	return f, true, nil
}

// joined keeps a run going when a join on a loaded source fails, unless the run is at its cap.
func joined(f *found, err error) error {
	if errors.Is(err, ErrOverCap) {
		return err
	}
	joinFailed(f, err)
	return nil
}

// weatherText words the weather answer: rides and trip speed on rain and snow weekdays against dry ones.
// joined is the days the weather joins before any holiday is left out.
func weatherText(a *Answer, days []dayCell, joined int) {
	n := numbers(a.Numbers)
	effects := weatherEffects(days)
	n.put("rain_mm", RainMM, 0)
	n.put("snow_mm", SnowMM, 0)
	n.put("joined_days", float64(joined), 0)
	var parts []string
	for _, c := range []string{"rain", "snow"} {
		ef, ok := effects[c]
		if !ok || ef.days < MinClassDays {
			continue
		}
		what := fmt.Sprintf("%s mm of rain or more", fmtN(RainMM, 0))
		if c == "snow" {
			what = fmt.Sprintf("%s mm of snow or more", fmtN(SnowMM, 0))
		}
		parts = append(parts, fmt.Sprintf("On the %s weekdays with %s, rides were %s and trip speed %s against the dry weekdays of the same month.",
			fmtN(n.put(c+"_days", float64(ef.days), 0), 0), what, signed(n.put(c+"_rides", 100*ef.rides, 1)), signed(n.put(c+"_speed", 100*ef.speed, 1))))
	}
	if len(parts) == 0 {
		a.Text = fmt.Sprintf("The weather joins on %s days, but no class has %s weekdays to compare.", fmtN(float64(joined), 0), fmtN(n.put("min_days", MinClassDays, 0), 0))
		return
	}
	left := ""
	if out := joined - len(days); out > 0 {
		left = fmt.Sprintf(" The %s federal holidays among them are left out.", fmtN(n.put("left_out", float64(out), 0), 0))
	}
	a.Text = fmt.Sprintf("The Central Park weather joins on %s days of the data.%s %s%s", fmtN(float64(joined), 0), left, strings.Join(parts, " "), tripSpeedLabel)
	a.Limits = []string{
		"One station for the whole city: rain in one borough may not fall at Central Park.",
		"The same month is held fixed, but a wet day can still differ in other ways, such as a holiday or a storm warning.",
		"These are matched rides, not demand: more riders may want a cab in the rain than find one.",
	}
}

func toStrings(rows []readout.Row) [][]string {
	out := make([][]string, 0, len(rows))
	for _, r := range rows {
		out = append(out, []string(r))
	}
	return out
}

// zone is one row of the zone lookup.
type zone struct{ name, borough string }

func (g grammar) zoneNames(ctx context.Context) (names map[string]zone, sqlText string, err error) {
	e, ok := g.ready(SourceZones)
	if !ok {
		return nil, "", nil
	}
	sqlText = ZoneNamesSQL(e)
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return nil, sqlText, err
	}
	names = map[string]zone{}
	for id, z := range readZoneRows(rows) {
		names[id] = zone{name: z.Name, borough: z.Borough}
	}
	return names, sqlText, nil
}

// putWords adds the numbers a name holds, such as a street number in a zone name, so the grounding check finds them.
func putWords(n numbers, text string) {
	for _, tok := range groundNumber.FindAllString(text, -1) {
		n.put("name_"+tok, mustFloat(strings.ReplaceAll(tok, ",", "")), 0)
	}
}

func boroughSQL(p Plan, e Enriched) string {
	c := cubeCTE(p, "place_band", []string{"place", "day_type", "extra"}, []Value{col("rows"), col("clean_rows"), mapValue("sums", p.Distance, "s_d"), mapValue("sums", "_duration", "s_t")})
	z := fmt.Sprintf(`SELECT %s AS place, max(borough) AS borough FROM %s WHERE _dataset_version = %d GROUP BY 1`, placeKey(joinColumn(e, "place")), enrichTable(e), e.Version)
	return fmt.Sprintf(`WITH c AS (%s), z AS (%s) SELECT coalesce(z.borough, 'not in the lookup') AS borough, c.extra, sum(c."rows"), sum(c."clean_rows"), sum(c."s_d"), sum(c."s_t") `+
		`FROM c LEFT JOIN z ON c.place = z.place WHERE c.day_type = 'weekday' GROUP BY 1, 2 ORDER BY 1, 2`, c, z)
}

type borough struct {
	name              string
	rides, dayD, dayT float64
}

func (b *borough) daySpeed() float64 { return b.dayD * secondsPerHour / max(b.dayT, 1) }

func (g grammar) tripBorough(ctx context.Context, _ tripCubes) (found, bool, error) {
	if g.p.Place == "" {
		return found{}, false, nil
	}
	q := Question{ID: "borough_rides", Text: "Which boroughs hold the weekday rides, and where are trips slowest?", Template: "trip.borough.metric",
		Slots: map[string]string{"dimension": "borough", "metric": "rides, trip speed", "day_type": "weekday"}, Metric: "rides and trip speed",
		Formula: "weekday rides and trip speed by the borough of the pickup zone", Columns: []string{g.p.Place, g.p.Distance},
		Enrichment: []string{SourceZones}, Method: MethodAggregate, Readiness: NeedsEnrichment}
	f := found{q: q, lever: ActPlace, support: g.rows, share: 1, what: "every weekday ride, by borough", needs: []need{{SourceZones, ReadyNow}}}
	f.a = Answer{Strength: StrengthObserved, Numbers: newNumbers(), Text: fmt.Sprintf("The data holds %s values but no names or boroughs. The TLC zone lookup would answer this.", words(g.p.Place))}
	e, ok := g.ready(SourceZones)
	if !ok {
		return f, true, nil
	}
	sqlText := boroughSQL(g.p, e)
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		err = joined(&f, err)
		return f, err == nil, err
	}
	all, total := readBoroughs(rows)
	if len(all) == 0 || total == 0 {
		joinFailed(&f, errors.New("no zone joined"))
		return f, true, nil
	}
	f.q.Readiness, f.a.SQL = ReadyNow, []string{sqlText}
	boroughText(&f.a, all, total)
	f.a.Where = fmt.Sprintf("the %s zones, %s of weekday rides", all[0].name, pct(all[0].rides/total))
	return f, true, nil
}

// readBoroughs sums the joined rows by borough, busiest first, with the day trip speed sums.
func readBoroughs(rows []readout.Row) (all []*borough, total float64) {
	by := map[string]*borough{}
	for _, r := range rows {
		if len(r) < 6 {
			continue
		}
		b := by[r[0]]
		if b == nil {
			b = &borough{name: r[0]}
			by[r[0]] = b
			all = append(all, b)
		}
		rides := mustFloat(r[2])
		b.rides += rides
		total += rides
		if r[1] == "day" {
			b.dayD, b.dayT = b.dayD+mustFloat(r[4]), b.dayT+mustFloat(r[5])
		}
	}
	slices.SortFunc(all, func(a, b *borough) int { return cmp.Or(cmp.Compare(b.rides, a.rides), strings.Compare(a.name, b.name)) })
	return all, total
}

// boroughText words the shares of weekday rides by borough and the slowest borough by day, of those with 1% of rides.
func boroughText(a *Answer, all []*borough, total float64) {
	n := numbers(a.Numbers)
	parts := make([]string, 0, len(all))
	slow := all[0]
	for i, b := range all {
		if b.rides/total < 0.001 {
			continue
		}
		parts = append(parts, fmt.Sprintf("%s %s", b.name, pctN(n, fmt.Sprintf("share_%d", i), b.rides/total)))
		if b.dayT > 0 && b.rides/total >= 0.01 && b.daySpeed() < slow.daySpeed() {
			slow = b
		}
	}
	putWords(n, strings.Join(parts, " "))
	for k, v := range map[string]float64{"hour_7": 7, "hour_18": 18, "minute_59": 59} {
		n.put(k, v, 0)
	}
	a.Text = fmt.Sprintf("Weekday rides by pickup borough: %s. By day (7:00 to 18:59) trips are slowest in %s, at %s.%s",
		strings.Join(parts, ", "), slow.name, fmtN(n.put("slow_speed", slow.daySpeed(), 1), 1)+" mph", tripSpeedLabel)
	a.Limits = []string{"These are matched rides, not demand."}
}

func forHireSQL(p Plan, e Enriched, from, to string) string {
	at := joinColumn(e, "time")
	fh := fmt.Sprintf(`SELECT %s AS place, count(*) AS n FROM %s WHERE _dataset_version = %d AND %s >= TIMESTAMP %s AND %s < TIMESTAMP %s GROUP BY 1`,
		placeKey(joinColumn(e, "place")), enrichTable(e), e.Version, at, lit(from+"-01 00:00:00"), at, lit(shift(to, 1)+"-01 00:00:00"))
	c := fmt.Sprintf(`SELECT place, sum("rows") AS yellow FROM %q WHERE %s AND month BETWEEN %s AND %s GROUP BY place`, Table(p.Dataset), where(p, "base"), lit(from), lit(to))
	return fmt.Sprintf(`WITH f AS (%s), c AS (%s) SELECT coalesce(c.place, f.place) AS place, coalesce(c.yellow, 0), coalesce(f.n, 0) FROM c FULL JOIN f ON c.place = f.place ORDER BY 2 DESC`, fh, c)
}

func (g grammar) tripForHire(ctx context.Context, _ tripCubes) (found, bool, error) {
	if g.p.Place == "" {
		return found{}, false, nil
	}
	hire := mustCandidate(SourceForHire)
	from, to, months := overlap(g.notes.months, &hire)
	if months == 0 {
		return found{}, false, nil
	}
	q := Question{ID: "for_hire_share", Text: "What share of pickups in the busiest zones went to for-hire vehicles instead of yellow cabs?", Template: "trip.forhire.share",
		Slots: map[string]string{"dimension": g.placeDimension(), "metric": "for-hire share of pickups"}, Metric: "for-hire share of pickups",
		Formula: "for-hire pickups over for-hire and yellow pickups by zone, in the months both cover", Columns: []string{g.p.Place, g.p.Time},
		Enrichment: []string{SourceForHire}, Method: MethodAggregate, Readiness: NeedsEnrichment}
	n := newNumbers()
	f := found{q: q, lever: ActPlace, support: g.rows, share: float64(months) / float64(max(len(g.notes.months), 1)),
		what: fmt.Sprintf("the %d months both cover, of %d", months, len(g.notes.months)), needs: []need{{SourceForHire, ReadyNow}}}
	putMonth(n, "from", from)
	putMonth(n, "to", to)
	n.put("months", float64(months), 0)
	f.a = Answer{Strength: StrengthObserved, Numbers: n,
		Text: fmt.Sprintf("The data holds no for-hire trips. The TLC for-hire records would answer this for %s to %s, %s months.", from, to, fmtN(float64(months), 0))}
	e, ok := g.ready(SourceForHire)
	if !ok {
		return f, true, nil
	}
	sqlText := forHireSQL(g.p, e, from, to)
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		err = joined(&f, err)
		return f, err == nil, err
	}
	f.q.Readiness, f.a.SQL = ReadyNow, []string{sqlText}
	g.forHireText(&f.a, readForHire(rows), from, to)
	return f, true, nil
}

// forHire is the yellow and for-hire pickups by zone, and the for-hire pickups that name no zone.
type forHire struct {
	zones        []zoneShare
	yellow, hire float64
	unzoned      float64
}

type zoneShare struct {
	place       string
	yellow, fhv float64
}

func readForHire(rows []readout.Row) forHire {
	var out forHire
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		y, h := mustFloat(r[1]), mustFloat(r[2])
		out.yellow += y
		out.hire += h
		if r[0] == "" {
			out.unzoned += h
			continue
		}
		out.zones = append(out.zones, zoneShare{strings.TrimSuffix(r[0], ".0"), y, h})
	}
	slices.SortFunc(out.zones, func(a, b zoneShare) int {
		return cmp.Or(cmp.Compare(b.yellow, a.yellow), strings.Compare(a.place, b.place))
	})
	return out
}

func (g grammar) forHireText(a *Answer, fh forHire, from, to string) {
	n := numbers(a.Numbers)
	top := fh.zones[:min(topAnswered, len(fh.zones))]
	parts := make([]string, 0, len(top))
	for i, z := range top {
		n.put(fmt.Sprintf("place_%d", i), mustFloat(z.place), 0)
		parts = append(parts, fmt.Sprintf("%s %s", g.placeOf(n, z.place), pctN(n, fmt.Sprintf("v_%d", i), z.fhv/max(z.yellow+z.fhv, 1))))
	}
	n.put("three", 3, 0)
	a.Text = fmt.Sprintf("From %s to %s the for-hire records hold %s pickups and the yellow cabs %s. %s of for-hire pickups name no zone. In the 3 busiest yellow zones the for-hire share of pickups was: %s.",
		from, to, fmtN(n.put("hire", fh.hire, 0), 0), fmtN(n.put("yellow", fh.yellow, 0), 0), sentence(pctN(n, "unzoned", fh.unzoned/max(fh.hire, 1))), strings.Join(parts, ", "))
	a.Limits = []string{
		"For-hire records name the base that dispatched the trip, not the app, and before 2017 many name no pickup zone.",
		fmt.Sprintf("High-volume app trip records start in %s, after this data ends.", HighVolumeStart),
	}
}

func mustCandidate(id string) Source {
	s, _ := CandidateByID(id)
	return s
}

// pointZoneCheck is the need check of the point-to-zone lookup: a copy whose place column holds a zone id in every
// month needs no point-to-zone join.
func (g grammar) pointZoneCheck(ctx context.Context) (NeedCheck, error) {
	out := NeedCheck{Source: SourcePointZone}
	if g.p.Place == "" {
		out.Needed, out.Reason = true, "the data holds no zone column; a copy with latitude and longitude needs the point-to-zone join"
		return out, nil
	}
	sqlText := fmt.Sprintf(`SELECT month, sum("rows"), sum(IF(place = '', "rows", 0)) FROM %q WHERE %s GROUP BY month ORDER BY month`, Table(g.p.Dataset), where(g.p, "base"))
	rows, err := g.m.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return out, err
	}
	var filled, months int
	var all, empty float64
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		months++
		all += mustFloat(r[1])
		empty += mustFloat(r[2])
		if mustFloat(r[2]) < mustFloat(r[1]) {
			filled++
		}
	}
	out.Needed = filled < months
	out.Reason = fmt.Sprintf("%s holds a zone id in %d of %d months (%s of rides), so no point-to-zone join is needed", g.p.Place, filled, months, pct(1-empty/max(all, 1)))
	if out.Needed {
		out.Reason = fmt.Sprintf("%s holds no zone id in %d of %d months; those months need the point-to-zone join", g.p.Place, months-filled, months)
	}
	return out, nil
}

// forHireCheck is the need check of the for-hire records: they start in 2015-01, so they overlap the data's months
// from then on at most.
func (g grammar) forHireCheck() NeedCheck {
	hire := mustCandidate(SourceForHire)
	from, to, n := overlap(g.notes.months, &hire)
	out := NeedCheck{Source: SourceForHire, Needed: n > 0}
	if n == 0 {
		out.Reason = fmt.Sprintf("for-hire records start in %s (TLC page, read 2026-12-18), after this data ends", ForHireStart)
		return out
	}
	out.Reason = fmt.Sprintf("for-hire records start in %s and high-volume app records in %s (TLC page, read 2026-12-18), so they overlap %d of %d months, %s to %s",
		ForHireStart, HighVolumeStart, n, len(g.notes.months), from, to)
	return out
}

// notTouching counts the pairs among the busiest zones that do not touch, by the zone neighbour table.
func notTouching(top []*place, e Enriched) (pairs, all int) {
	touch := map[[2]string]bool{}
	for _, p := range e.Pairs {
		a, b := p[0], p[1]
		if a > b {
			a, b = b, a
		}
		touch[[2]string{a, b}] = true
	}
	for i := range top {
		for j := i + 1; j < len(top); j++ {
			a, b := top[i].id, top[j].id
			if a > b {
				a, b = b, a
			}
			all++
			if !touch[[2]string{a, b}] {
				pairs++
			}
		}
	}
	return pairs, all
}

// CuratedForHire names the curated answer of yellow pickups against for-hire pickups by year.
const CuratedForHire = "yellow_vs_fhv"

// ForHireYearsSQL is the for-hire share of all pickups by year in the years both the cube and the loaded for-hire
// records cover: year, for-hire share, yellow and for-hire pickups.
func ForHireYearsSQL(p Plan, e Enriched) string {
	at := joinColumn(e, "time")
	fh := fmt.Sprintf(`SELECT CAST(year(%s) AS varchar) AS y, count(*) AS n FROM %s WHERE _dataset_version = %d GROUP BY 1`, at, enrichTable(e), e.Version)
	c := fmt.Sprintf(`SELECT substr(month, 1, 4) AS y, sum("rows") AS yellow FROM %q WHERE %s AND month >= %s GROUP BY 1`, Table(p.Dataset), where(p, "month"), lit(ForHireStart))
	return fmt.Sprintf(`WITH f AS (%s), c AS (%s) SELECT c.y, CAST(f.n AS double) / (f.n + c.yellow), c.yellow + f.n FROM c JOIN f ON c.y = f.y ORDER BY 1`, fh, c)
}
