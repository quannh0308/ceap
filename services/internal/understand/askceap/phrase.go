package askceap

import (
	"errors"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	placeholder = regexp.MustCompile(`\{([a-z0-9_]+)\}`)
	anyDigit    = regexp.MustCompile(`\d`)
	ErrDigit    = errors.New("the model's text holds a digit")
	ErrUnknown  = errors.New("the model's text names an unknown number")
)

// Phrases are the number phrases code writes, by the name of their number.
type Phrases map[string]string

// BuildPhrases writes a phrase for every number, with its sign word and its unit.
func BuildPhrases(c *Checked, n Numbers) Phrases {
	out := Phrases{}
	for name, v := range n {
		out[name] = c.phraseOf(name, v, n)
	}
	return out
}

func (c *Checked) phraseOf(name string, v float64, n Numbers) string {
	switch {
	case name == "hidden_groups":
		if v == 1 {
			return "1 small group hidden"
		}
		return fmt.Sprintf("%s small groups hidden", formatNumber(v, true))
	case strings.HasPrefix(name, "diff_"):
		return c.diffPhrase(strings.TrimPrefix(name, "diff_"), v, n)
	case strings.HasPrefix(name, "pct_"):
		return changeWords(v)
	case strings.HasPrefix(name, "share_"):
		return formatPercent(v*100) + c.shareCounts(strings.TrimPrefix(name, "share_"), n)
	case strings.HasPrefix(strings.TrimPrefix(name, "total_"), HitsPrefix):
		return formatNumber(v, true)
	case strings.HasPrefix(strings.TrimPrefix(name, "total_"), BasePrefix):
		return formatNumber(v, true) + " " + c.rowNoun()
	case name == LeftOutName:
		return c.leftOutWords(v)
	case strings.HasPrefix(name, PerCopyPrefix):
		if m, ok := c.measureOf(strings.TrimPrefix(name, PerCopyPrefix)); ok {
			return c.valuePhrase(m, v)
		}
	}
	if m, ok := c.measureOf(name); ok {
		return c.valuePhrase(m, v) + c.blankGroup(name, m) + c.countsOf(name, n) + c.afterClean(name, m, n)
	}
	if t, ok := c.tenthsLiteral(name); ok {
		return t
	}
	if day, ok := c.dayPhrase(name, v); ok {
		return day + c.timeColumnNote(name)
	}
	if month, ok := c.monthPhrase(name); ok {
		return month + c.timeColumnNote(name)
	}
	return strconv.FormatFloat(v, 'f', -1, 64) + c.timeColumnNote(name)
}

// timeColumnNote names the time column a time filter read when it is not the table's own time, as in "2017 (by order
// delivered customer date)": orders in 2017 would else read as orders bought in 2017.
func (c *Checked) timeColumnNote(name string) string {
	if c.Table.Cube || c.Table.MainTime == "" {
		return ""
	}
	for _, f := range c.Plan.Filters {
		_, column, cut := timeCut(f.Column)
		if !cut {
			column = f.Column
		}
		col, ok := c.Table.Column(column)
		if !ok || !col.Time || column == c.Table.MainTime || !strings.HasPrefix(name, slug(f.Column)+"_") {
			continue
		}
		return " (by " + c.columnWords(column) + ")"
	}
	return ""
}

// shareCounts writes "(49,108 of 53,628 invoices)" after a group's share of the total, so the answer says the group's
// own count too; " of the total" when code read no total.
func (c *Checked) shareCounts(name string, n Numbers) string {
	m, ok := c.measureOf(name)
	part, okP := n[name]
	total, okT := n["total_"+m.Name]
	if !ok || !okP || !okT {
		return ofTotal
	}
	return fmt.Sprintf(" (%s of %s %s)", formatNumber(part, true), formatNumber(total, true), c.countNoun(m.Name))
}

// dayPhrase writes a filter's day number, such as 20230101 on a GHCN date column, as a date: 1 Jan 2023.
func (c *Checked) dayPhrase(name string, v float64) (string, bool) {
	for _, f := range c.Plan.Filters {
		col, ok := c.Table.Column(f.Column)
		if !ok || !col.Time || !col.Number() || !strings.HasPrefix(name, slug(f.Column)+"_") {
			continue
		}
		if t, err := time.Parse("20060102", strconv.FormatFloat(v, 'f', 0, 64)); err == nil && v == math.Trunc(v) {
			return t.Format("2 Jan 2006"), true
		}
	}
	return "", false
}

// monthPhrase writes a filter's month, such as 2015-01, as a person reads it: January 2015.
func (c *Checked) monthPhrase(name string) (string, bool) {
	for _, f := range c.Plan.Filters {
		vals := filterValues(f)
		if period, ok := periodOf(f); ok {
			vals = []string{period}
		}
		for _, v := range vals {
			if monthValue.MatchString(v) && name == slug(f.Column)+"_"+slug(v) {
				if t, err := time.Parse("2006-01", v); err == nil {
					return t.Format("January 2006"), true
				}
			}
		}
	}
	return "", false
}

// measureOf finds the measure a number belongs to: the measure named first in the number's name.
func (c *Checked) measureOf(name string) (Measure, bool) {
	if m, ok := c.longestMeasure(name); ok {
		return m, true
	}
	return c.longestMeasure(strings.TrimPrefix(name, "total_"))
}

// longestMeasure is the measure with the longest name that the number's name starts with.
func (c *Checked) longestMeasure(name string) (Measure, bool) {
	best := -1
	for i, m := range c.Plan.Measures {
		if (name == m.Name || strings.HasPrefix(name, m.Name+"_")) && (best < 0 || len(m.Name) > len(c.Plan.Measures[best].Name)) {
			best = i
		}
	}
	if best < 0 {
		return Measure{}, false
	}
	return c.Plan.Measures[best], true
}

// blankGroup says that a number is of the group whose one group column holds no value, as in "113,641 trips with no
// value for passenger count".
func (c *Checked) blankGroup(name string, m Measure) string {
	if !c.blank || len(c.Plan.Groups) != 1 || name != m.Name+"_blank" {
		return ""
	}
	return " with " + BlankWords + " for " + c.columnWords(c.Plan.Groups[0])
}

// countsOf writes "(12,559 of 31,610 card payments)" after a share whose hit and base counts code read.
func (c *Checked) countsOf(name string, n Numbers) string {
	total, bare := "", name
	if strings.HasPrefix(name, "total_") {
		total, bare = "total_", strings.TrimPrefix(name, "total_")
	}
	hits, okH := n[total+HitsPrefix+bare]
	base, okB := n[total+BasePrefix+bare]
	if !okH || !okB {
		return ""
	}
	return fmt.Sprintf(" (%s of %s)", formatNumber(hits, true), formatNumber(base, true)+" "+c.rowNoun())
}

// leftOutWords is the count of rows a cube mean leaves out, in words.
func (c *Checked) leftOutWords(v float64) string {
	return c.rowCount(v) + " left out"
}

// rowCount is a count of the table's rows with its noun: 1 card payment, 5 rows.
func (c *Checked) rowCount(v float64) string {
	if v == 1 {
		return "1 " + strings.TrimSuffix(c.rowNoun(), "s")
	}
	return formatNumber(v, true) + " " + c.rowNoun()
}

const afterCleanWords = " after the clean rules "

// afterClean says that a cube mean with no groups is over the clean rows only, and how many rows that leaves out.
func (c *Checked) afterClean(name string, m Measure, n Numbers) string {
	left, ok := n[LeftOutName]
	if !ok || name != m.Name && name != "total_"+m.Name || !c.overCleanValues(m) {
		return ""
	}
	return afterCleanWords + "(" + c.leftOutWords(left) + ")"
}

// rowNoun is what one row of the table is, in the plural: card payments, rides, or rows.
func (c *Checked) rowNoun() string {
	noun := strings.TrimSpace(c.Table.Noun)
	switch {
	case noun == "":
		return "rows"
	case strings.HasSuffix(noun, "s"):
		return noun
	}
	return noun + "s"
}

func (c *Checked) countLike(m Measure) bool {
	kind, _ := measureKind(m.Measure)
	return kind == "count" || kind == KindPeople || kind == KindDistinct || slices.Contains(cubeCounts, m.Measure)
}

func (c *Checked) valuePhrase(m Measure, v float64) string {
	kind, _ := measureKind(m.Measure)
	switch {
	case kind == "share" || kind == "avg" && c.flagColumn(m.Column):
		return formatPercent(v * 100)
	case c.countLike(m):
		return formatNumber(v, true) + " " + oneOf(c.countNoun(m.Name), v) + c.distinctBy(m) + c.countedLabel(m)
	}
	if t, ok := c.tenthsPhrase(m, v); ok {
		return t
	}
	if u := c.unitOf(m); u != "" {
		return formatNumber(v, false) + " " + u
	}
	if n := c.summedNoun(m); n != "" {
		return formatNumber(v, true) + " " + oneOf(n, v)
	}
	return formatNumber(v, false)
}

// summedNoun is the plural noun a total of a whole-number column is named for, such as items for the total quantity:
// a total of things says the things, "3,965,728 items".
func (c *Checked) summedNoun(m Measure) string {
	kind, args := measureKind(m.Measure)
	if kind != "sum" {
		return ""
	}
	column := first(args, m.Column)
	if col, ok := c.Table.Column(column); c.Table.Cube || !ok || !strings.Contains(strings.ToLower(col.Type), "int") {
		return ""
	}
	noun, _ := countedThing(m.Name)
	if w := strings.Fields(noun); len(w) != 1 || singular(w[0]) == w[0] || strings.Contains(words(column), singular(w[0])) {
		return ""
	}
	return noun
}

// ghcnUnits are the GHCN-Daily elements and the unit their data value is kept in: TMAX 339 is 33.9 °C, kept in tenths,
// and SNOW 59 is 59 mm, kept whole.
var ghcnUnits = map[string]struct {
	unit, tenths string
}{
	"TMAX": {"°C", "tenths of a degree"}, "TMIN": {"°C", "tenths of a degree"}, "TAVG": {"°C", "tenths of a degree"},
	"TOBS": {"°C", "tenths of a degree"}, "PRCP": {"mm", "tenths of a mm"}, "SNOW": {"mm", ""}, "SNWD": {"mm", ""},
}

// tenthsPhrase writes a GHCN data value of one element in its real unit, with the stored number after it when the
// element is kept in tenths: a value column read for an element held to one value, such as element = TMAX.
func (c *Checked) tenthsPhrase(m Measure, v float64) (string, bool) {
	kind, _ := measureKind(m.Measure)
	if !strings.EqualFold(m.Column, "data_value") || !slices.Contains([]string{"max", "min", "avg", "sum", "approx_percentile"}, kind) {
		return "", false
	}
	u, ok := c.ghcnElement()
	if !ok {
		return "", false
	}
	if u.tenths == "" {
		return formatNumber(v, v == math.Trunc(v)) + " " + u.unit, true
	}
	return fmt.Sprintf("%s %s (stored as %s %s)", strconv.FormatFloat(math.Round(v)/10, 'f', 1, 64), u.unit, formatNumber(v, v == math.Trunc(v)), u.tenths), true
}

// tenthsLiteral writes a filter value on a GHCN data value kept in tenths in its real unit: 300 reads 30.0 °C.
func (c *Checked) tenthsLiteral(name string) (string, bool) {
	for _, f := range c.Plan.Filters {
		for _, v := range filterAny(f) {
			if inUnit, unit, ok := c.tenthsValue(f.Column, v); ok && name == slug(f.Column)+"_"+slug(valueText(v)) {
				return strconv.FormatFloat(inUnit, 'f', 1, 64) + " " + unit, true
			}
		}
	}
	return "", false
}

func filterAny(f Filter) []any {
	if vals, ok := f.Value.([]any); ok {
		return vals
	}
	return []any{f.Value}
}

// ghcnElement is the unit of the GHCN element the plan holds the element column to, such as TMAX.
func (c *Checked) ghcnElement() (struct{ unit, tenths string }, bool) {
	for _, f := range c.Plan.Filters {
		e, ok := f.Value.(string)
		u, known := ghcnUnits[strings.ToUpper(e)]
		if ok && known && f.Op == "=" && strings.EqualFold(f.Column, "element") {
			return u, true
		}
	}
	return struct{ unit, tenths string }{}, false
}

// tenthsValue is a filter value on a GHCN data value kept in tenths in its real unit, such as 30 for 300 tenths of a
// degree: a question says over 30 degrees, and the plan filters over 300.
func (c *Checked) tenthsValue(column string, v any) (value float64, unit string, ok bool) {
	n, isNumber := v.(float64)
	u, ok := c.ghcnElement()
	if !isNumber || !ok || u.tenths == "" || !strings.EqualFold(column, "data_value") {
		return 0, "", false
	}
	return n / 10, u.unit, true
}

func (c *Checked) flagColumn(name string) bool {
	col, ok := c.Table.Column(name)
	return ok && col.Flag()
}

func (c *Checked) unitOf(m Measure) string {
	kind, args := measureKind(m.Measure)
	if kind == KindDerived {
		return derivedUnit(args[0])
	}
	col := m.Column
	if c.Table.Cube && len(args) > 0 {
		col = args[0]
	}
	return c.Table.Units[col]
}

func (c *Checked) diffPhrase(measure string, v float64, n Numbers) string {
	m, ok := c.measureOf(measure)
	if !ok {
		return formatNumber(v, false)
	}
	kind, _ := measureKind(m.Measure)
	pct := ""
	if p, ok := n["pct_"+measure]; ok {
		pct = " (" + signed(p) + "%)"
	}
	abs := math.Abs(v)
	switch {
	case kind == "share":
		return fmt.Sprintf("%s percentage points %s%s", formatNumber(abs*100, false), sign(v, "higher", "lower"), c.changeWords())
	case c.countLike(m):
		return fmt.Sprintf("%s %s %s%s%s", formatNumber(abs, true), sign(v, "more", "fewer"), c.countNoun(m.Name), pct, c.changeWords())
	}
	unit := c.unitOf(m)
	if unit != "" {
		unit = " " + unit
	}
	return fmt.Sprintf("%s%s %s%s%s", formatNumber(abs, false), unit, sign(v, "higher", "lower"), pct, c.changeWords())
}

// changeWords names the two groups a change compares, so the words cannot turn it round: "in WARN than in INFO".
func (c *Checked) changeWords() string {
	if c.changeFrom == "" {
		return ""
	}
	return fmt.Sprintf(" in %s than in %s", c.changeTo, c.changeFrom)
}

func sign(v float64, up, down string) string {
	if v < 0 {
		return down
	}
	if v == 0 {
		return "no different"
	}
	return up
}

func changeWords(p float64) string {
	switch {
	case p < 0:
		return "a " + formatPercent(-p) + " drop"
	case p > 0:
		return "a " + formatPercent(p) + " rise"
	}
	return "no change"
}

func signed(p float64) string {
	s := strconv.FormatFloat(math.Round(p*10)/10, 'f', 1, 64)
	if p > 0 {
		return "+" + s
	}
	return s
}

func formatPercent(p float64) string {
	return strconv.FormatFloat(math.Round(p*10)/10, 'f', 1, 64) + "%"
}

// formatNumber writes a whole number with thousands separators, and any other number with two decimals, or three
// significant digits when it is under one.
func formatNumber(v float64, whole bool) string {
	neg := v < 0
	v = math.Abs(v)
	var s string
	switch {
	case whole || v >= 1000:
		s = thousands(strconv.FormatFloat(math.Round(v), 'f', 0, 64))
	case v > 0 && v < 1:
		s = strconv.FormatFloat(v, 'g', 3, 64)
	default:
		s = strconv.FormatFloat(v, 'f', 2, 64)
	}
	if neg {
		return "-" + s
	}
	return s
}

func thousands(digits string) string {
	var b strings.Builder
	for i, r := range digits {
		if i > 0 && (len(digits)-i)%3 == 0 {
			b.WriteByte(',')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// genericCounts are count names that say nothing of what is counted; the table's own noun says it instead.
var genericCounts = []string{"rows", "row_count", "count", "n", "cnt", "records", "total", "total_rows", "num_rows"}

// oneOf is a count's noun for its number: 1 trip, 2 trips.
func oneOf(noun string, v float64) string {
	if v != 1 {
		return noun
	}
	i := strings.LastIndex(noun, " ")
	return noun[:i+1] + singular(noun[i+1:])
}

// countedLabel says what a cube's label or payment count counts when the count's name does not: "44,216,279 rides
// paid in cash", "532 transactions with fraud".
func (c *Checked) countedLabel(m Measure) string {
	if !c.Table.Cube {
		return ""
	}
	name := words(m.Name)
	switch m.Measure {
	case "card", "cash":
		if !strings.Contains(name, m.Measure) {
			return map[string]string{"card": " paid by card", "cash": " paid in cash"}[m.Measure]
		}
	case "outcome":
		if o := c.outcomeWords(); !strings.Contains(name, o) {
			return " with " + o
		}
	}
	return ""
}

func (c *Checked) countNoun(name string) string {
	if slices.Contains(genericCounts, name) && c.Table.Noun != "" || c.offHomeWords(words(name)) {
		return c.rowNoun()
	}
	noun, counted := countedThing(name)
	switch {
	case noun == "" && c.Table.Noun != "":
		return c.rowNoun()
	case noun == "":
		return words(name)
	case (counted || c.namesOutcome(noun)) && !strings.HasSuffix(noun, "s") && c.Table.Noun != "":
		return noun + " " + c.rowNoun()
	}
	return noun
}

// namesOutcome says whether a count's noun is the outcome a label marks, such as fraud: a count of fraud is a count of
// the rows with it, "4,116 fraud transactions".
func (c *Checked) namesOutcome(noun string) bool {
	for _, o := range []string{c.Table.Outcome, LabelWords(c.Table.Label)} {
		if o != "" && strings.EqualFold(strings.TrimSpace(o), noun) {
			return true
		}
	}
	return false
}

// countWordsOnly are the words of a count's name that say it counts, not what it counts.
var countWordsOnly = []string{"count", "counts", "cnt", "num", "number", "n", "total", "tally"}

// nameStops start a comparison in a count's name, which the filters say: "days over 30c" is days. A name is cut there and
// at its first number, and loses the small words left hanging at its end: rides_in_2016 is rides.
var (
	nameStops   = []string{"over", "under", "above", "below", "exceeding", "than"}
	nameHanging = []string{"in", "on", "at", "by", "of", "for", "from", "with", "during", "since", "before", "after", "per", "where", "and"}
)

// countedThing is the noun of a count's name, without its count words and its qualifier: fraud_count is fraud,
// days_over_30c is days. counted says the name ended in a count word, so its noun names a kind of row, not the rows.
func countedThing(name string) (noun string, counted bool) {
	tokens := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == '_' || r == ' ' })
	for len(tokens) > 0 && slices.Contains(countWordsOnly, tokens[0]) {
		tokens = tokens[1:]
		if len(tokens) > 0 && tokens[0] == "of" {
			tokens = tokens[1:]
		}
	}
	for i, t := range tokens {
		if slices.Contains(nameStops, t) || strings.ContainsAny(t, "0123456789") {
			tokens = tokens[:i]
			break
		}
	}
	for len(tokens) > 0 && slices.Contains(nameHanging, tokens[len(tokens)-1]) {
		tokens = tokens[:len(tokens)-1]
	}
	for len(tokens) > 0 && slices.Contains(countWordsOnly, tokens[len(tokens)-1]) {
		tokens, counted = tokens[:len(tokens)-1], true
	}
	return strings.Join(tokens, " "), counted
}

// distinctBy says which column a count of distinct things counts when its name does not say it: distinct products
// counted by description, not by stock code.
func (c *Checked) distinctBy(m Measure) string {
	kind, args := measureKind(m.Measure)
	if _, _, cut := timeCut(first(args, "")); kind != KindDistinct || cut {
		return ""
	}
	by := strings.TrimSuffix(c.Table.columnNoun(args[0]), "s")
	if !strings.Contains(words(m.Name), by) {
		return " (counted by " + words(args[0]) + ")"
	}
	if strings.Contains(strings.ToLower(c.Table.Noun), by) && idSuffix.MatchString(args[0]) {
		return " (distinct " + words(args[0]) + "s)"
	}
	return ""
}

func words(name string) string { return strings.ReplaceAll(name, "_", " ") }

// FillCode puts the number phrases in the placeholders of a text code wrote.
func FillCode(text string, p Phrases) string {
	return placeholder.ReplaceAllStringFunc(text, func(m string) string {
		if phrase, ok := p[m[1:len(m)-1]]; ok {
			return phrase
		}
		return m
	})
}

// Fill checks the model's text and puts the number phrases in its placeholders. The text may hold no digit of its
// own and may name only numbers code wrote.
func Fill(text string, p Phrases) (string, error) {
	if anyDigit.MatchString(placeholder.ReplaceAllString(text, "")) {
		return "", ErrDigit
	}
	var missing error
	out := placeholder.ReplaceAllStringFunc(text, func(m string) string {
		name := m[1 : len(m)-1]
		phrase, ok := p[name]
		if !ok {
			missing = fmt.Errorf("%w: %s", ErrUnknown, name)
		}
		return phrase
	})
	return out, missing
}
