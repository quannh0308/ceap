package cube

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

const (
	ShapeMeasure  = "measurement"
	TimeDayNumber = "day_number"
	UnitCelsius   = "celsius"
	UnitMm        = "mm"
	minDecadeDays = 3000
	stretchDays   = 3
	firstDayNum   = 17000101
	lastDayNum    = 22001231
)

var (
	readingName  = regexp.MustCompile(`(?i)^(data_)?value$|^reading$|^measurement$|^obs(ervation)?_value$`)
	variableName = regexp.MustCompile(`(?i)^element$|^variable$|^parameter$|^metric$|^measure(ment)?_type$|^quantity$|^sensor_type$`)
	stationName  = regexp.MustCompile(`(?i)station|sensor|site|device|location|^id$`)
	dayNumName   = regexp.MustCompile(`(?i)date|day`)
	yearInName   = regexp.MustCompile(`\b(18|19|20)\d\d\b`)
)

// Element is what a reading code holds: its words, how many raw units make one shown unit, and the shown unit.
type Element struct {
	Words string
	Scale float64
	Unit  string
}

// elements are the GHCN-Daily element codes (https://www.ncei.noaa.gov/pub/data/ghcn/daily/readme.txt): temperatures in
// tenths of a degree Celsius, rain in tenths of a millimetre, snowfall and snow depth in millimetres.
var elements = map[string]Element{
	"TMAX": {"daily max temperature", 10, UnitCelsius},
	"TMIN": {"daily min temperature", 10, UnitCelsius},
	"TAVG": {"daily mean temperature", 10, UnitCelsius},
	"PRCP": {"rain", 10, UnitMm},
	"SNOW": {"snowfall", 1, UnitMm},
	"SNWD": {"snow depth", 1, UnitMm},
}

// dayNumber is a whole-number column named as a date whose values read as yyyymmdd, such as 20230101.
func dayNumber(c dataset.ColumnProfile) bool {
	if !numeric(c) || !dayNumName.MatchString(c.Name) || c.Min == nil || c.Max == nil {
		return false
	}
	lo, errLo := strconv.ParseInt(*c.Min, 10, 64)
	hi, errHi := strconv.ParseInt(*c.Max, 10, 64)
	if errLo != nil || errHi != nil || lo < firstDayNum || hi > lastDayNum {
		return false
	}
	_, errA := time.Parse("20060102", *c.Min)
	_, errB := time.Parse("20060102", *c.Max)
	return errA == nil && errB == nil
}

// measureTime is the time column of a measurement table and its kind: a date or a yyyymmdd day number.
func measureTime(t business.Table) (name, kind string) {
	if start, _ := times(t); start != "" {
		return start, TimeCalendar
	}
	for i := range t.Columns {
		if dayNumber(t.Columns[i]) {
			return t.Columns[i].Name, TimeDayNumber
		}
	}
	return "", ""
}

// measureColumns are the value, the variable and the place of readings over time; value is "" when the table holds none.
func measureColumns(t business.Table) (value, variable, place string) {
	value = find(t, readingName, numeric)
	variable = find(t, variableName, func(c dataset.ColumnProfile) bool {
		return c.Type == "string" && c.DistinctCount >= 1 && c.DistinctCount <= 500
	})
	place = find(t, stationName, func(c dataset.ColumnProfile) bool { return c.Type == "string" && c.Name != variable })
	return value, variable, place
}

// MeasureSeries are a measurement table's value column and the column that says what each row's value measures, such
// as data_value and element; ok is false on any other table.
func MeasureSeries(t business.Table) (value, series string, ok bool) {
	if Shape(t) != ShapeMeasure {
		return "", "", false
	}
	value, series, _ = measureColumns(t)
	return value, series, true
}

// isMeasure is readings over time: a time, a numeric value and the variable each row measures, with no fare and no
// log level.
func isMeasure(t business.Table) bool {
	tm, _ := measureTime(t)
	value, variable, _ := measureColumns(t)
	start, end := times(t)
	noFare := clean.FindColumns(t.Columns, start, end).Fare == ""
	return tm != "" && value != "" && variable != "" && noFare && find(t, levelName, anyColumn) == ""
}

func planMeasure(p *Plan, t business.Table) {
	p.Time, p.TimeKind = measureTime(t)
	value, variable, place := measureColumns(t)
	p.Measures, p.Type, p.Place = []string{value}, variable, place
	if c, ok := t.Column(place); ok {
		p.Places = c.DistinctCount
		if c.DistinctCount == 1 && len(c.TopValues) > 0 {
			p.PlaceName = c.TopValues[0].Value
		}
	}
	p.Rules = nil
}

// measureRead is one element's daily values from the cube: day, mean value, readings.
type measureRead struct {
	kind  string
	days  []string
	means []float64
}

// tellMeasure tells readings over time: each element's span, the latest full year's extremes, rain and snow, and how
// the temperature moved between the first and last full decades.
func tellMeasure(ctx context.Context, q readout.QueryRunner, p Plan, places int64) ([]Statement, error) {
	spans, err := readGrain(ctx, q, p, "kind", []string{"kind"}, []Value{col("rows"), mapValue("counts", p.Measures[0], "n")})
	if err != nil {
		return nil, err
	}
	first, last, err := daySpan(ctx, q, p)
	if err != nil || last.IsZero() {
		return nil, err
	}
	byKind := map[string]int64{}
	if places > 1 {
		exact, kinds, perr := readPlaces(ctx, q, p)
		if perr != nil {
			p.PlacesEstimated = true
		} else {
			places, byKind = exact, kinds
		}
	}
	out := []Statement{coverage(p, spans, first, last, places)}
	year := storyYear(p.Year, first, last)
	if year < first.Year() {
		return out, nil
	}
	known := knownKinds(spans)
	if len(known) == 0 {
		return out, nil
	}
	who := func(kind string) string { return kindPlaceWords(p, places, byKind, kind) }
	told, err := tellYear(ctx, q, p, year, known, who)
	if err != nil {
		return nil, err
	}
	out = append(out, told...)
	decades, err := readDecades(ctx, q, p)
	if err != nil {
		return nil, err
	}
	if s, ok := warming(decades, who("TMAX")); ok {
		out = append(out, s)
	}
	return out, nil
}

// storyYear is the year the family's name gives when the readings hold all of it, else the last full year.
func storyYear(named int, first, last time.Time) int {
	full := last.Year()
	if last.Month() != time.December || last.Day() != 31 {
		full--
	}
	if named > first.Year() && named <= full {
		return named
	}
	return full
}

// NamedYear is the one year a family's name gives, such as 2023 in "NOAA 2023", or 0.
func NamedYear(name string) int {
	years := yearInName.FindAllString(strings.ReplaceAll(name, "_", " "), -1)
	if len(years) != 1 {
		return 0
	}
	y, _ := strconv.Atoi(years[0])
	return y
}

// tellYear is the year's hottest stretch and coldest night, and its rain and snow days.
func tellYear(ctx context.Context, q readout.QueryRunner, p Plan, year int, known []string, who func(string) string) ([]Statement, error) {
	daily, sqlText, filter, err := readYear(ctx, q, p, year, known)
	if err != nil {
		return nil, err
	}
	var out []Statement
	if s, ok := extremes(daily, year, who("TMAX"), sqlText, filter); ok {
		out = append(out, s)
	}
	for _, k := range []string{"PRCP", "SNOW"} {
		if s, ok := wetDays(daily[k], k, year, who(k), sqlText, filter); ok {
			out = append(out, s)
		}
	}
	return out, nil
}

func knownKinds(spans Cells) []string {
	var out []string
	for _, c := range spans.Rows {
		if _, ok := elements[c.Key[0]]; ok {
			out = append(out, c.Key[0])
		}
	}
	slices.Sort(out)
	return out
}

func placeWords(p Plan, places int64) string {
	switch {
	case places > 1 && p.PlacesEstimated:
		return fmt.Sprintf("across about %s %ss", count(float64(places)), placeNoun(p.Place))
	case places > 1:
		return fmt.Sprintf("across %s %ss", count(float64(places)), placeNoun(p.Place))
	case p.PlaceName != "":
		return fmt.Sprintf("at %s %s", placeNoun(p.Place), p.PlaceName)
	}
	return ""
}

// kindPlaceWords says which places a statement about one kind of reading covers, for any measurement table: every
// place when each reports that kind, else only the places that report it, so a mean over some stations never reads
// as a mean over all of them.
func kindPlaceWords(p Plan, places int64, byKind map[string]int64, kind string) string {
	n, ok := byKind[kind]
	if !ok || n >= places || n < 1 {
		return placeWords(p, places)
	}
	return fmt.Sprintf("across the %s %ss that report the %s", count(float64(n)), placeNoun(p.Place), elementName(kind))
}

// readPlaces counts the places exactly, in all and per kind of reading, from the table's own rows: a profile's
// distinct count is an estimate, and a count a sentence states must be the one a query of the data gives.
func readPlaces(ctx context.Context, q readout.QueryRunner, p Plan) (total int64, byKind map[string]int64, err error) {
	byKind = map[string]int64{}
	if p.Place == "" || p.Type == "" {
		return p.Places, byKind, nil
	}
	sqlText := fmt.Sprintf(`SELECT CAST(%q AS varchar), count(DISTINCT %q), grouping(%q) FROM %q WHERE _dataset_version = %d GROUP BY GROUPING SETS ((%q), ())`,
		p.Type, p.Place, p.Type, "ds_"+p.Dataset, p.Version, p.Type)
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return 0, nil, fmt.Errorf("count the places of %s: %w", p.Dataset, err)
	}
	total = p.Places
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		n, perr := strconv.ParseInt(r[1], 10, 64)
		if perr != nil {
			continue
		}
		if r[2] == "1" {
			total = n
			continue
		}
		byKind[r[0]] = n
	}
	return total, byKind, nil
}

// MeasurePlace is the column a measurement table's readings come from and what one of its values is; ok is false on
// any other table or when no column names a place.
func MeasurePlace(t business.Table) (column, noun string, ok bool) {
	if Shape(t) != ShapeMeasure {
		return "", "", false
	}
	_, _, place := measureColumns(t)
	return place, placeNoun(place), place != ""
}

// placeNoun is what one place of the readings is; a bare id column reads as a station.
func placeNoun(col string) string {
	w := strings.TrimSuffix(strings.ToLower(words(col)), " id")
	if w == "id" || w == "" {
		return "station"
	}
	return w
}

func daySpan(ctx context.Context, q readout.QueryRunner, p Plan) (first, last time.Time, err error) {
	sqlText := fmt.Sprintf(`SELECT min(day), max(day) FROM %q WHERE %s AND day <> ''`, Table(p.Dataset), where(p, "base"))
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return first, last, fmt.Errorf("read the days of %s: %w", p.Dataset, err)
	}
	if len(rows) == 0 || len(rows[0]) < 2 {
		return first, last, nil
	}
	first, _ = time.Parse(time.DateOnly, rows[0][0])
	last, _ = time.Parse(time.DateOnly, rows[0][1])
	return first, last, nil
}

func coverage(p Plan, spans Cells, first, last time.Time, places int64) Statement {
	rows := slices.Clone(spans.Rows)
	slices.SortStableFunc(rows, func(a, b Cell) int { return cmp.Compare(b.N["rows"], a.N["rows"]) })
	var total float64
	for _, c := range rows {
		total += c.N["rows"]
	}
	parts := make([]string, 0, 3)
	bars := make([]Point, 0, 3)
	for _, c := range rows[:min(3, len(rows))] {
		parts = append(parts, fmt.Sprintf("%s %s", elementName(c.Key[0]), pct(c.N["rows"]/max(total, 1))))
		bars = append(bars, Point{c.Key[0], c.N["rows"]})
	}
	text := fmt.Sprintf("Readings of %s kinds from %s to %s%s; the most kept: %s.", count(float64(len(rows))),
		first.Format("2 Jan 2006"), last.Format("2 Jan 2006"), strings.TrimSuffix(" "+placeWords(p, places), " "), strings.Join(parts, ", "))
	return Statement{ID: "kinds", Text: text, Value: float64(len(rows)), Unit: UnitCount, Denominator: "kinds of reading",
		SQL: spans.SQL, Cells: spans.Where, Chart: ChartBar, Points: bars, Size: 0.1}
}

// elementName is a reading code in words when CEAP knows it: PRCP reads "rain".
func elementName(code string) string {
	if e, ok := elements[code]; ok {
		return e.Words
	}
	return strings.ReplaceAll(code, "_", " ")
}

func readYear(ctx context.Context, q readout.QueryRunner, p Plan, year int, kinds []string) (daily map[string]measureRead, sqlText, filter string, err error) {
	quoted := make([]string, len(kinds))
	for i, k := range kinds {
		quoted[i] = lit(k)
	}
	m := lit(p.Measures[0])
	filter = fmt.Sprintf("%s AND day LIKE %s AND kind IN (%s)", where(p, "base"), lit(strconv.Itoa(year)+"-%"), strings.Join(quoted, ", "))
	sqlText = fmt.Sprintf(`SELECT kind, day, sum(element_at(sums, %s)) / sum(element_at(counts, %s)) FROM %q WHERE %s AND element_at(counts, %s) > 0 GROUP BY kind, day ORDER BY kind, day`,
		m, m, Table(p.Dataset), filter, m)
	rows, err := q.RunQuery(ctx, sqlText, nil)
	if err != nil {
		return nil, "", "", fmt.Errorf("read %d of %s: %w", year, p.Dataset, err)
	}
	daily = map[string]measureRead{}
	for _, r := range rows {
		if len(r) < 3 {
			continue
		}
		v, perr := strconv.ParseFloat(r[2], 64)
		if perr != nil {
			continue
		}
		e := daily[r[0]]
		e.kind, e.days, e.means = r[0], append(e.days, r[1]), append(e.means, v/elements[r[0]].Scale)
		daily[r[0]] = e
	}
	return daily, sqlText, filter, nil
}

// extremes is the hottest stretch and the coldest day of the year.
func extremes(daily map[string]measureRead, year int, who, sqlText, filter string) (Statement, bool) {
	hot, cold := daily["TMAX"], daily["TMIN"]
	if len(hot.means) < stretchDays || len(cold.means) == 0 {
		return Statement{}, false
	}
	at, best := 0, math.Inf(-1)
	for i := 0; i+stretchDays <= len(hot.means); i++ {
		var s float64
		for _, v := range hot.means[i : i+stretchDays] {
			s += v
		}
		if s/stretchDays > best {
			at, best = i, s/stretchDays
		}
	}
	top := slices.Index(hot.means, slices.Max(hot.means))
	low := slices.Index(cold.means, slices.Min(cold.means))
	text := fmt.Sprintf("In %d%s the hottest %d days in a row, %s to %s, averaged %s °C max; the hottest day was %s at %s °C and the coldest night %s at %s °C.",
		year, comma(who), stretchDays, dayWords(hot.days[at]), dayWords(hot.days[at+stretchDays-1]), deg(best),
		dayWords(hot.days[top]), deg(hot.means[top]), dayWords(cold.days[low]), deg(cold.means[low]))
	return Statement{ID: "extremes", Text: text, Value: round(best, 1), Unit: UnitCelsius, Denominator: fmt.Sprintf("daily max temperature, %d", year),
		SQL: sqlText, Cells: filter + " AND kind IN ('TMAX', 'TMIN')", Size: 0.6}, true
}

// wetDays counts the days of the year with rain or snow above zero, the total and the wettest day.
func wetDays(r measureRead, code string, year int, who, sqlText, filter string) (Statement, bool) {
	if len(r.means) == 0 {
		return Statement{}, false
	}
	var n int
	var total float64
	bars := make([]Point, 12)
	for i := range bars {
		bars[i].Label = time.Month(i + 1).String()[:3]
	}
	for i, v := range r.means {
		if v > 0 {
			n++
			total += v
			if m, err := time.Parse(time.DateOnly, r.days[i]); err == nil {
				bars[m.Month()-1].Value++
			}
		}
	}
	if n == 0 {
		return Statement{}, false
	}
	top := slices.Index(r.means, slices.Max(r.means))
	what := map[string]string{"PRCP": "Rain fell", "SNOW": "Snow fell"}[code]
	text := fmt.Sprintf("%s on %d of %d days in %d%s, %s mm in all; the wettest day was %s with %s mm.",
		what, n, len(r.means), year, comma(who), mm(round(total, 1)), dayWords(r.days[top]), mm(r.means[top]))
	if code == "SNOW" {
		text = fmt.Sprintf("%s on %d of %d days in %d%s, %s mm in all; the most on one day was %s mm on %s.",
			what, n, len(r.means), year, comma(who), mm(round(total, 1)), mm(r.means[top]), dayWords(r.days[top]))
	}
	return Statement{ID: "days_" + strings.ToLower(code), Text: text, Value: float64(n), Unit: UnitDays, Denominator: fmt.Sprintf("days with %s readings in %d", elements[code].Words, year),
		SQL: sqlText, Cells: filter + " AND kind = " + lit(code), Chart: ChartBar, Points: bars, Size: 0.5 + float64(n)/float64(max(len(r.means), 1))/10}, true
}

func readDecades(ctx context.Context, q readout.QueryRunner, p Plan) (Cells, error) {
	m := p.Measures[0]
	return readGrain(ctx, q, p, "month", []string{"substr(month, 1, 3)", "kind"}, []Value{mapValue("counts", m, "n"), mapValue("sums", m, "s")})
}

// warming compares the mean daily max temperature of the first and the last decade with readings on most days.
func warming(decades Cells, who string) (Statement, bool) {
	var full []Cell
	for _, c := range decades.Rows {
		if c.Key[1] == "TMAX" && c.N["n"] >= minDecadeDays {
			full = append(full, c)
		}
	}
	if len(full) < 2 {
		return Statement{}, false
	}
	slices.SortFunc(full, func(a, b Cell) int { return cmp.Compare(a.Key[0], b.Key[0]) })
	mean := func(c Cell) float64 { return c.N["s"] / c.N["n"] / elements["TMAX"].Scale }
	a, b := full[0], full[len(full)-1]
	diff := mean(b) - mean(a)
	way := "higher"
	if diff < 0 {
		way = "lower"
	}
	bars := make([]Point, 0, len(full))
	for _, c := range full {
		bars = append(bars, Point{c.Key[0] + "0s", round(mean(c), 2)})
	}
	text := fmt.Sprintf("The daily max temperature%s averaged %s °C in the %s0s and %s °C in the %s0s, %s °C %s.",
		comma(who), deg(mean(a)), a.Key[0], deg(mean(b)), b.Key[0], deg(math.Abs(diff)), way)
	return Statement{ID: "decades", Text: text, Value: round(diff, 2), Unit: UnitCelsius, Denominator: "the mean daily max temperature of a decade",
		SQL: decades.SQL, Cells: decades.Where + " AND kind = 'TMAX'", Chart: ChartLine, Points: bars, Size: 0.7 + math.Abs(diff)/10}, true
}

func comma(who string) string {
	if who == "" {
		return ""
	}
	return " " + who
}

func dayWords(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.Format("2 Jan")
}

func deg(v float64) string { return strconv.FormatFloat(v, 'f', 1, 64) }

func mm(v float64) string {
	if v == math.Trunc(v) {
		return count(v)
	}
	return strconv.FormatFloat(v, 'f', 1, 64)
}

// SpanDays is how many days a measurement table's time column covers, from its profile; 0 when it cannot be read.
func SpanDays(t business.Table, p Plan) int {
	c, ok := t.Column(p.Time)
	if !ok || c.Min == nil || c.Max == nil {
		return 0
	}
	layout := time.DateOnly
	lo, hi := *c.Min, *c.Max
	switch {
	case p.TimeKind == TimeDayNumber:
		layout = "20060102"
	case len(lo) < len(layout) || len(hi) < len(layout):
		return 0
	default:
		lo, hi = lo[:len(layout)], hi[:len(layout)]
	}
	a, errA := time.Parse(layout, lo)
	b, errB := time.Parse(layout, hi)
	if errA != nil || errB != nil {
		return 0
	}
	return int(b.Sub(a).Hours()/24) + 1
}

// LongestMeasure is the measurement table with the longest history: readings learn from years, not rows, so a
// station kept since 1869 tells more than a year of many stations.
func LongestMeasure(tables []business.Table) (Plan, bool) {
	var best Plan
	most := -1
	for _, t := range tables {
		if Shape(t) != ShapeMeasure {
			continue
		}
		p := buildPlan(t, ShapeMeasure)
		if d := SpanDays(t, p); d > most {
			best, most = p, d
		}
	}
	return best, most >= 0
}

// ElementName is a reading code in words when CEAP knows it, such as "daily max temperature" for TMAX.
func ElementName(code string) string { return elementName(code) }

// ElementTitle is ElementName with a capital first letter, to start a line.
func ElementTitle(code string) string {
	w := elementName(code)
	return strings.ToUpper(w[:1]) + w[1:]
}

// ReadingValue writes a raw reading in its shown unit when CEAP knows the code: TMAX 350 reads "35.0 °C".
func ReadingValue(code string, raw float64) string {
	e, ok := elements[code]
	switch {
	case !ok:
		return strings.TrimSpace(strconv.FormatFloat(raw, 'f', 1, 64) + nameUnit(code))
	case e.Unit == UnitCelsius:
		return deg(raw/e.Scale) + " °C"
	}
	return mm(math.Round(raw/e.Scale*10)/10) + " mm"
}

// nameUnit is the unit a series name carries in its last word, such as humidity_pct or temp_c, as a value suffix.
func nameUnit(code string) string {
	words := strings.FieldsFunc(strings.ToLower(code), func(r rune) bool { return r == '_' || r == ' ' || r == '-' })
	if len(words) < 2 {
		return ""
	}
	return map[string]string{"pct": "%", "percent": "%", "c": " °C", "celsius": " °C", "f": " °F", "mm": " mm", "cm": " cm", "kg": " kg",
		"kwh": " kWh", "kw": " kW", "ppm": " ppm", "lux": " lux", "hpa": " hPa", "ms": " ms", "s": " s"}[words[len(words)-1]]
}

// UnitNote says, for a series whose unit neither CEAP nor its name knows, that the data names none, so a bare number
// never reads as if its unit were known; "" for any other series.
func UnitNote(code string) string {
	if KnownElement(code) || nameUnit(code) != "" {
		return ""
	}
	return " (the data names no unit for it)"
}

// KnownElements are the reading codes CEAP knows, sorted, as a SQL list such as 'PRCP', 'SNOW'.
func KnownElements() string {
	codes := slices.Sorted(maps.Keys(elements))
	for i, c := range codes {
		codes[i] = lit(c)
	}
	return strings.Join(codes, ", ")
}

// ReadableSeries is whether a series reads in words: CEAP knows its code, or its name is words such as air_temp. A bare
// code of capitals and digits, such as WDF2, that CEAP does not know is left out, since its name says nothing.
func ReadableSeries(code string) bool {
	return KnownElement(code) || strings.ToUpper(code) != code
}

// KnownElement is whether CEAP knows a reading code's words and unit.
func KnownElement(code string) bool {
	_, ok := elements[code]
	return ok
}
