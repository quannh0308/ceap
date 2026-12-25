package askceap

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// ReadAs is the line code renders from the canonical plan, so a person sees what question CEAP answered.
func ReadAs(c *Checked) string {
	parts := []string{c.measureWords()}
	if noun := c.Table.Noun; noun != "" && noun != "row" && noun != "rows" {
		parts[0] += " in " + noun + " data"
	}
	if len(c.twins) > 0 {
		parts[0] += " of " + words(c.Table.Dataset)
	}
	var fs []string
	for _, f := range c.Plan.Filters {
		if share := c.shareColumn(); (share == "" || f.Column != share) && !c.kindSaid(f) {
			fs = append(fs, c.filterWords(f))
		}
	}
	if len(fs) > 0 {
		parts = append(parts, "where "+strings.Join(fs, " and "))
	}
	if len(c.Plan.Groups) > 0 {
		var gs []string
		for _, g := range c.Plan.Groups {
			gs = append(gs, c.columnWords(g))
		}
		parts = append(parts, "by "+strings.Join(gs, " and "))
	}
	return strings.Join(parts, ", ")
}

func (c *Checked) measureWords() string {
	out := make([]string, 0, len(c.Plan.Measures))
	for _, m := range c.Plan.Measures {
		out = append(out, c.oneMeasureWords(m))
	}
	return strings.Join(out, " and ")
}

func (c *Checked) oneMeasureWords(m Measure) string {
	kind, args := measureKind(m.Measure)
	switch kind {
	case "rows", "count":
		return c.countWordsOf(m)
	case KindPeople:
		return "the count of unique " + c.rowNoun()
	case KindDistinct:
		if cut, column, ok := timeCut(args[0]); ok {
			return "the count of " + cut + "s by " + c.columnWords(column)
		}
		return "the count of distinct " + c.Table.columnNoun(args[0])
	case "clean_rows":
		return "the count of clean rows"
	case "outcome":
		return "the count of " + c.rowNoun() + " with " + c.outcomeWords()
	case "card", "cash":
		return "the count of " + kind + " payments"
	case "sum":
		return "the total " + c.columnWords(first(args, m.Column))
	case "mean", "avg":
		if kind == "avg" && c.flagColumn(m.Column) {
			return "the share of " + c.rowNoun() + " with " + flagWords(c.columnWords(m.Column))
		}
		return "the mean " + c.columnWords(first(args, m.Column))
	case "share":
		return c.shareWords(m, args)
	case "quantile":
		return fmt.Sprintf("the %s quantile of %s", args[1], c.columnWords(args[0]))
	case KindDerived:
		d, _ := DerivedOf(args[0])
		return d.Words
	case "approx_percentile":
		return fmt.Sprintf("the %s quantile of %s", args[0], c.columnWords(m.Column))
	}
	return "the " + kind + " " + c.columnWords(m.Column)
}

// countWordsOf words a count: of rows, or of the rows that hold a value for its column unless the plan filters it.
func (c *Checked) countWordsOf(m Measure) string {
	switch {
	case m.Column == "" && !c.Table.Cube:
		return "the count of " + c.rowNoun()
	case m.Column == "":
		return "the count of rows"
	case slices.ContainsFunc(c.Plan.Filters, func(f Filter) bool { return f.Column == m.Column }):
		return "the count of " + c.rowNoun()
	}
	return "the count of " + c.rowNoun() + " with a value for " + c.columnWords(m.Column)
}

// shareWords words a share: on a base table the rows its column's filters pick, on a cube its two counts.
func (c *Checked) shareWords(m Measure, args []string) string {
	if c.Table.Cube {
		return fmt.Sprintf("the share of %s among %s", c.countWords(args[0]), c.countWords(args[1]))
	}
	var fs []string
	for _, f := range c.Plan.Filters {
		if f.Column == m.Column {
			fs = append(fs, c.filterWords(f))
		}
	}
	return fmt.Sprintf("the share of %s where %s", c.rowNoun(), strings.Join(fs, " and "))
}

// flagWords drops the "is" or "has" of a 0/1 column's name: is fraud becomes fraud.
func flagWords(w string) string {
	for _, p := range []string{"is ", "has "} {
		if strings.HasPrefix(w, p) {
			return strings.TrimPrefix(w, p)
		}
	}
	return w
}

func first(args []string, or string) string {
	if c := or; c != "" {
		return c
	}
	if len(args) > 0 {
		return args[0]
	}
	return ""
}

func (c *Checked) countWords(m string) string {
	switch m {
	case "rows":
		return "all rows"
	case "clean_rows":
		return "clean rows"
	case "outcome":
		return "rows with " + c.outcomeWords()
	case "card", "cash":
		return m + " payments"
	}
	if k, args := measureKind(m); k == "sum" {
		return "the total " + words(args[0])
	}
	return m
}

// outcomeWords names the label the outcome count counts, such as fraud.
func (c *Checked) outcomeWords() string {
	if c.Table.Outcome != "" {
		return c.Table.Outcome
	}
	return "the outcome"
}

// LabelWords names a label column in words: isFraud and is_fraud are fraud, Churn is churn.
func LabelWords(column string) string {
	var b strings.Builder
	for i, r := range column {
		if r >= 'A' && r <= 'Z' && i > 0 {
			b.WriteByte(' ')
		}
		b.WriteRune(r)
	}
	w := strings.ToLower(strings.ReplaceAll(b.String(), "_", " "))
	for _, p := range []string{"is ", "has "} {
		w = strings.TrimPrefix(w, p)
	}
	return strings.TrimSpace(w)
}

func (c *Checked) columnWords(name string) string {
	if cut, column, ok := timeCut(name); ok {
		return cut + " of " + c.columnWords(column)
	}
	if join, column, ok := lookupColumn(name); ok && c.Lookup != nil {
		for _, col := range c.Lookup.Columns {
			if col.Name == column && col.Words != "" {
				return col.Words
			}
		}
		return join + " " + words(column)
	}
	if w, ok := c.byValueWords(name); ok {
		return w
	}
	if col, ok := c.Table.Column(name); ok && col.Words != "" {
		return col.Words
	}
	return words(name)
}

// byValueWords words the keys of the by_value grain: its band is the column its kind filter names, such as passenger
// count, else value, and its kind is column.
func (c *Checked) byValueWords(name string) (string, bool) {
	if c.Grain.Name != GrainByValue || name != "kind" && name != "band" {
		return "", false
	}
	if kind := c.kindValue(); name == "band" && kind != "" {
		return c.columnWords(kind), true
	}
	return map[string]string{"kind": "column", "band": "value"}[name], true
}

// kindValue is the column a by_value plan's kind filter names, such as passenger_count, whose value its band holds.
func (c *Checked) kindValue() string {
	for _, f := range c.Plan.Filters {
		if f.Column == "kind" && f.Op == "=" {
			return fmt.Sprint(f.Value)
		}
	}
	return ""
}

// kindSaid says a by_value plan's kind filter is said by its band: "passenger count is 1", not "value is 1 and
// column is passenger_count".
func (c *Checked) kindSaid(f Filter) bool {
	if c.Grain.Name != GrainByValue || f.Column != "kind" || c.kindValue() == "" {
		return false
	}
	return slices.Contains(c.Plan.Groups, "band") || slices.ContainsFunc(c.Plan.Filters, func(b Filter) bool { return b.Column == "band" })
}

func (c *Checked) filterWords(f Filter) string {
	col := c.columnWords(f.Column)
	switch f.Op {
	case "in":
		if IsMerchantColumn(f.Column) {
			return "merchant code is one of " + namesOf(filterCodes(f))
		}
		var vs []string
		for _, v := range f.Value.([]any) {
			vs = append(vs, columnCodeName(c.realColumn(f), valueText(v)))
		}
		return col + " is " + strings.Join(vs, " or ")
	case "between":
		vs := f.Value.([]any)
		return fmt.Sprintf("%s is from %s to %s", col, valueText(vs[0]), valueText(vs[1]))
	case OpContains:
		return fmt.Sprintf("%s holds %s", col, valueText(f.Value))
	}
	if other, ok := otherColumnOf(f); ok {
		return c.comparisonWords(f, col, other)
	}
	op := map[string]string{"=": "is", "!=": "is not", "<": "is under", "<=": "is at most", ">": "is over", ">=": "is at least"}[f.Op]
	if IsMerchantColumn(f.Column) && f.Op == "=" {
		return fmt.Sprintf("merchant code is %s", namesOf(filterCodes(f)))
	}
	if yes, ok := c.flagValue(f); ok && (f.Op == "=" || f.Op == "!=") {
		if yes == (f.Op == "=") {
			return col + " is yes"
		}
		return col + " is no"
	}
	if inUnit, unit, ok := c.tenthsValue(f.Column, f.Value); ok {
		return fmt.Sprintf("%s %s %s %s", col, op, strconv.FormatFloat(inUnit, 'f', 1, 64), unit)
	}
	return fmt.Sprintf("%s %s %s", col, op, columnCodeName(c.realColumn(f), valueText(f.Value)))
}

// comparisonWords words a filter that compares two columns: times by before and after, numbers by under and over.
func (c *Checked) comparisonWords(f Filter, col, other string) string {
	words := map[string]string{"<": "is under", "<=": "is at most", ">": "is over", ">=": "is at least"}
	if oc, ok := c.Table.Column(f.Column); ok && oc.Time {
		words = map[string]string{"<": "is before", "<=": "is on or before", ">": "is after", ">=": "is on or after"}
	}
	return fmt.Sprintf("%s %s %s", col, words[f.Op], c.columnWords(other))
}

var askedNumber = regexp.MustCompile(`(^|[^\w.-])(\d+)([^\w-]|$)`)

// CheckNamedNumbers refuses a plan that leaves out a number the question names, such as the year 1996 or the 60 of
// "over 60 months": each one must be a filter value or the limit, else the answer could be about another year.
func CheckNamedNumbers(text string, c *Checked) error {
	literals := map[string]bool{strconv.Itoa(c.Plan.Limit): true}
	for _, f := range c.Plan.Filters {
		c.addLiterals(literals, f)
	}
	c.timeAmountLiterals(text, literals)
	for _, m := range askedNumber.FindAllStringSubmatch(text, -1) {
		if n := strings.TrimLeft(m[2], "0"); n != "" && !literals[n] {
			return refuse("the question names %s, but the plan neither filters on it nor uses it as the limit", m[2])
		}
	}
	return nil
}

var comparisonWord = regexp.MustCompile(`(?i)\b(more than|greater than|higher than|over|above|exceeding|at least|no less than|less than|fewer than|lower than|under|below|at most|no more than)\s+(-?\d[\d,]*(?:\.\d+)?)`)

var comparisonOp = map[string]string{"more than": ">", "greater than": ">", "higher than": ">", "over": ">", "above": ">", "exceeding": ">",
	"at least": ">=", "no less than": ">=", "less than": "<", "fewer than": "<", "lower than": "<", "under": "<", "below": "<",
	"at most": "<=", "no more than": "<="}

// CheckComparisonWords refuses a filter whose comparison is not the one the question's words name next to its number:
// "over 30" is > 30, never >= 30.
func CheckComparisonWords(text string, c *Checked) error {
	for _, m := range comparisonWord.FindAllStringSubmatch(text, -1) {
		want, n := comparisonOp[strings.ToLower(m[1])], strings.TrimLeft(strings.ReplaceAll(m[2], ",", ""), "0")
		for _, f := range c.Plan.Filters {
			literals := map[string]bool{}
			c.addLiterals(literals, f)
			if literals[n] && strings.ContainsAny(f.Op, "<>") && f.Op != want {
				return refuse("the question says %q, which is %s %s, but the plan filters %s %s", m[0], want, m[2], f.Column, f.Op)
			}
		}
	}
	return nil
}

var digits = regexp.MustCompile(`\d+`)

// addLiterals adds the numbers a filter names; a yyyymmdd day number also names its year.
func (c *Checked) addLiterals(literals map[string]bool, f Filter) {
	vals, ok := f.Value.([]any)
	if !ok {
		vals = []any{f.Value}
	}
	col, _ := c.Table.Column(f.Column)
	for _, v := range vals {
		if inUnit, _, ok := c.tenthsValue(f.Column, v); ok && inUnit == math.Trunc(inUnit) {
			literals[strconv.FormatFloat(inUnit, 'f', -1, 64)] = true
		}
		for _, part := range digits.FindAllString(sqlValue(v), -1) {
			literals[strings.TrimLeft(part, "0")] = true
			if col.DayNumber && len(part) == 8 {
				literals[part[:4]] = true
			}
		}
	}
}

const minNamedValue = 4

// CheckAgainstQuestion refuses a plan the question's own words contradict: a number or a known value it leaves out,
// a share or a change it does not compute, or a filter the question never asked for. A plan a person picked or sent
// again is not checked against the words.
func CheckAgainstQuestion(text string, s *Scope, c *Checked) error {
	for _, check := range []func() error{
		func() error { return c.foldDeliveryDate(text) },
		func() error { c.foldPlainCount(text); return nil },
		func() error { c.foldTimeCount(text); return nil },
		func() error { return c.checkUnnamedIDs(text) },
		func() error { return c.resolveMerchants(text, s) },
		func() error { return c.checkTimeAmounts(text) },
		func() error { return CheckNamedNumbers(text, c) },
		func() error { return CheckComparisonWords(text, c) },
		func() error { return CheckShareAsked(text, c) },
		func() error { return c.checkBroadFilters(text, s) },
		func() error { return CheckNamedValues(text, s, c) },
		func() error { return CheckChangeAsked(text, c) },
		func() error { return CheckAskedFilters(text, c) },
		c.checkOneSeries,
		func() error { return CheckStartTime(text, c) },
		func() error { return CheckPaymentAsked(text, s, c) },
		func() error { return c.checkCodeHomes(text) },
		func() error { return CheckLineTime(text, s, c) },
		func() error { return c.foldColumnNoun(text) },
		func() error { return c.checkCountUnit(text) },
	} {
		if err := check(); err != nil {
			return err
		}
	}
	c.groupNoun = askedGroup(text)
	c.Notes = append(c.Notes, c.everydayNotes(text)...)
	c.Notes = append(c.Notes, c.seriesNotes(strings.ToLower(text))...)
	c.Notes = append(c.Notes, c.labelNotes(strings.ToLower(text))...)
	c.Notes = append(c.Notes, c.spellingNotes(text)...)
	c.Notes = append(c.Notes, c.negatedNotes(strings.ToLower(text))...)
	return nil
}

// realColumn is the data column a filter reads: on a cube the kind key holds the type column, and on the by_value
// grain the value key holds the column its kind filter names.
func (c *Checked) realColumn(f Filter) string {
	if !c.Table.Cube {
		return f.Column
	}
	switch {
	case f.Column == "kind" && c.Grain.Name != GrainByValue:
		if col, ok := c.Table.Column("kind"); ok {
			return strings.ReplaceAll(col.Words, " ", "_")
		}
	case f.Column == "band" && c.Grain.Name == GrainByValue:
		for _, k := range c.Plan.Filters {
			if k.Column == "kind" {
				return fmt.Sprint(k.Value)
			}
		}
	}
	return f.Column
}

// checkCodeHomes refuses a plan that reads a code the question names in words, such as withdrawals, on a column the
// words do not mean, when the plan's table can filter the column they do mean.
func (c *Checked) checkCodeHomes(text string) error {
	low := strings.ToLower(text)
	for _, f := range c.Plan.Filters {
		column := c.realColumn(f)
		for _, v := range filterValues(f) {
			if !offHome(column, v) || containsWord(text, v) || !codeNamed(low, v) {
				continue
			}
			home := codeHomes[strings.ToUpper(v)]
			if !c.canFilterHome(home) {
				continue
			}
			if c.Table.Cube {
				return refuse("the question's words mean %s on the %s column, not on %s; use the %s grain with kind = %s and band = %s", v, home, column, GrainByValue, home, v)
			}
			return refuse("the question's words mean %s on the %s column, not on %s; filter %s = %s", v, home, column, home, v)
		}
	}
	return nil
}

func (c *Checked) canFilterHome(home string) bool {
	if !c.Table.Cube {
		_, ok := c.Table.Column(home)
		return ok
	}
	_, ok := c.Table.grain(GrainByValue)
	return ok && slices.Contains(c.Table.ByValue, home)
}

func filterValues(f Filter) []string {
	vals, ok := f.Value.([]any)
	if !ok {
		vals = []any{f.Value}
	}
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, fmt.Sprint(v))
	}
	return out
}

// offHomeWords says whether an answer text names, in words, a code its plan reads on a column the words do not mean,
// such as withdrawals for the type VYBER.
func (c *Checked) offHomeWords(text string) bool {
	low := strings.ToLower(text)
	for _, f := range c.Plan.Filters {
		column := c.realColumn(f)
		for _, v := range filterValues(f) {
			if !offHome(column, v) {
				continue
			}
			for _, w := range codeWords[strings.ToUpper(v)] {
				if strings.Contains(low, strings.ToLower(w)) {
					return true
				}
			}
		}
	}
	return false
}

// CheckNamedValues refuses a plan that leaves out a known value the question names, such as Manhattan: the plan must
// filter on it or group by its column, else the answer could be about all the data.
func CheckNamedValues(text string, s *Scope, c *Checked) error {
	for _, col := range namedColumns(s, c) {
		for _, v := range col.values {
			if !valueNamed(text, v) {
				continue
			}
			if !c.usesValue(col.name, v) {
				return record("the question names %s, a value of %s, but the plan neither filters on it nor groups by %s", v, col.name, col.name)
			}
		}
	}
	return nil
}

type namedColumn struct {
	name   string
	values []string
}

func namedColumns(s *Scope, c *Checked) []namedColumn {
	var out []namedColumn
	for _, col := range c.Table.Columns {
		values := slices.Concat(col.Values, c.Table.Rare[col.Name])
		if col.Name == "kind" {
			values = slices.DeleteFunc(slices.Clone(values), func(v string) bool { return slices.Contains(c.Table.ByValue, v) })
		}
		if len(values) > 0 {
			out = append(out, namedColumn{col.Name, values})
		}
	}
	for i := range s.Lookups {
		for _, col := range s.Lookups[i].Columns {
			if len(col.Values) > 0 {
				out = append(out, namedColumn{s.Lookups[i].Name + "." + col.Name, col.Values})
			}
		}
	}
	return out
}

func containsWord(text, v string) bool {
	re := regexp.MustCompile(`(?i)(^|[^\pL\d_])` + regexp.QuoteMeta(v) + `($|[^\pL\d_])`)
	return re.MatchString(text)
}

// usesValue says whether the plan filters on the value, or on its column, or groups by the column.
func (c *Checked) usesValue(column, v string) bool {
	for _, g := range c.Plan.Groups {
		if g == column {
			return true
		}
	}
	for _, f := range c.Plan.Filters {
		if strings.Contains(strings.ToLower(fmt.Sprint(f.Value)), strings.ToLower(v)) {
			return true
		}
	}
	return false
}

var (
	changeAsked = regexp.MustCompile(`(?i)\b(gain(ed|s)?|los[et]|lost|drop(ped|s)?|grow(th|n|s)?|grew|change[ds]?|difference|versus|vs|compared?|rise|fell|fall)\b`)
	yearInText  = regexp.MustCompile(`\b(19|20)\d{2}\b`)
)

// CheckChangeAsked refuses a plan for a change between two named years that does not group by a time column: a
// range or a sum over both years would answer another question.
func CheckChangeAsked(text string, c *Checked) error {
	if !changeAsked.MatchString(text) || len(uniqueYears(text)) < 2 {
		return nil
	}
	for _, g := range c.Plan.Groups {
		if _, _, cut := timeCut(g); cut || g == GroupYear || g == "month" || g == "day" {
			return nil
		}
	}
	return refuse("the question asks for a change between two years, but the plan does not group by year; group by year and filter to those years")
}

func uniqueYears(text string) []string {
	var out []string
	for _, y := range yearInText.FindAllString(text, -1) {
		if !slices.Contains(out, y) {
			out = append(out, y)
		}
	}
	return out
}

var valueWord = regexp.MustCompile(`[\pL]{3,}`)

// CheckAskedFilters refuses a plan that filters on a value the question never names, such as chip and swipe payments
// for "how many card payments": a text value needs one of its words in the question, and a true/false column its
// name. A by_value column, a year and a time column are cut from the question's own numbers, so they pass.
func CheckAskedFilters(text string, c *Checked) error {
	low := strings.ToLower(text)
	for _, f := range c.Plan.Filters {
		if f.Column == "kind" && c.Grain.ByKind || f.Column == GroupYear || f.Column == "month" || f.Column == "day" || f.Column == "hour" {
			continue
		}
		if c.seriesPick(f) {
			continue
		}
		if !c.filterAsked(low, f) && !c.labelAsked(low, f) && !c.negatedAsked(low, f) {
			if f.Asked != "" && negationAsked.MatchString(low) {
				return record("the plan filters %s on %v, which the question does not ask for; the question says %q in negated words, so filter %s != "+
					"the one value those words name without the negation, with that asked", f.Column, f.Value, f.Asked, f.Column)
			}
			return record("the plan filters %s on %v, which the question does not ask for", f.Column, f.Value)
		}
	}
	return nil
}

// seriesPick says whether a filter picks the one series a measurement plan reads its readings in, such as element =
// TMIN for the lowest reading: readings of different series cannot be mixed, so the plan must pick one, and the
// answer says which it read.
func (c *Checked) seriesPick(f Filter) bool {
	if c.Table.Series == "" || f.Column != c.Table.Series || f.Op != "=" || !c.readsReading() {
		return false
	}
	_, text := f.Value.(string)
	return text
}

func (c *Checked) readsReading() bool {
	for _, m := range c.Plan.Measures {
		if m.Column == c.Table.Reading {
			return true
		}
	}
	return slices.ContainsFunc(c.Plan.Filters, func(f Filter) bool { return f.Column == c.Table.Reading })
}

// checkOneSeries refuses a plan that reads a measurement table's readings across its series: a count of readings
// over 35 that mixes temperatures with humidity answers no question.
func (c *Checked) checkOneSeries() error {
	if c.Table.Series == "" || !c.readsReading() || slices.Contains(c.Plan.Groups, c.Table.Series) {
		return nil
	}
	if slices.ContainsFunc(c.Plan.Filters, c.seriesPick) {
		return nil
	}
	return refuse("column %s holds readings of different kinds; filter %s = the one kind whose readings answer the question, or group by %s", c.Table.Reading, c.Table.Series, c.Table.Series)
}

// seriesNotes say which series a measurement plan read when the question does not name it.
func (c *Checked) seriesNotes(low string) []string {
	var out []string
	for _, f := range c.Plan.Filters {
		if v := fmt.Sprint(f.Value); c.seriesPick(f) && !namesValue(low, v) && !namesEveryday(low, v) {
			out = append(out, fmt.Sprintf("CEAP read the question as the %s readings (%s %s).", cube.ElementName(v), c.columnWords(f.Column), v))
		}
	}
	return out
}

func (c *Checked) filterAsked(low string, f Filter) bool {
	vals, ok := f.Value.([]any)
	if !ok {
		vals = []any{f.Value}
	}
	for _, v := range vals {
		switch v.(type) {
		case float64:
			continue
		case bool:
			if !namesColumn(low, f.Column) {
				return false
			}
			continue
		}
		col, ok := c.Table.Column(f.Column)
		if ok && col.Time || !namesValueAmong(low, fmt.Sprint(v), slices.Concat(col.Values, c.Table.Rare[f.Column])) && !codeNamed(low, fmt.Sprint(v)) && !namesEveryday(low, fmt.Sprint(v)) {
			return ok && col.Time
		}
	}
	return true
}

func namesValue(low, v string) bool {
	words := valueWord.FindAllString(strings.ToLower(strings.ReplaceAll(v, "_", " ")), -1)
	for _, w := range words {
		if strings.Contains(low, w) {
			return true
		}
	}
	return len(words) == 0
}

func namesColumn(low, column string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(column), func(r rune) bool { return r == '_' || r == '.' }) {
		if len(w) >= minNamedValue && w != "flag" && strings.Contains(low, strings.TrimSuffix(w, "s")) {
			return true
		}
	}
	return false
}

var (
	endTime   = regexp.MustCompile(`(?i)drop|end|finish|clos|arriv`)
	startTime = regexp.MustCompile(`(?i)pick|start|creat|begin|open`)
)

// CheckStartTime refuses a plan that cuts the rows by an end time, such as the dropoff time, when the table has a
// start time and the question does not name the end: rides in 2014 are the rides picked up in 2014.
func CheckStartTime(text string, c *Checked) error {
	if c.Table.Cube || endTime.MatchString(text) {
		return nil
	}
	start := ""
	for _, col := range c.Table.Columns {
		if col.Time && !col.Hidden && startTime.MatchString(col.Name) {
			start = col.Name
		}
	}
	for _, name := range append(slices.Clone(c.Plan.Groups), filterColumns(c.Plan.Filters)...) {
		if _, col, ok := timeCut(name); ok {
			name = col
		}
		if col, ok := c.Table.Column(name); ok && col.Time && start != "" && endTime.MatchString(name) {
			return refuse("the plan cuts the rows by %s, an end time the question does not name; use the start time %s", name, start)
		}
	}
	return nil
}

var paymentAsked = regexp.MustCompile(`(?i)\b(card|cash)[- ](paid|payments?|rides?|trips?|fares?)\b|\b(paid|pay|payments?)\s+(by|with|in)\s+(card|cash)\b`)

// CheckPaymentAsked refuses a plan for card or cash rides that reads all rides: on data with a payment type column,
// "rides paid by card" must filter that column, or count card or cash payments.
func CheckPaymentAsked(text string, s *Scope, c *Checked) error {
	if !paymentAsked.MatchString(text) || !s.hasColumn(paymentColumn) {
		return nil
	}
	for _, f := range c.Plan.Filters {
		if f.Column == paymentColumn || f.Column == "kind" && f.Value == paymentColumn {
			return nil
		}
	}
	for _, m := range c.Plan.Measures {
		if strings.Contains(m.Measure, "card") || strings.Contains(m.Measure, "cash") {
			return nil
		}
	}
	return refuse("the question asks about card or cash payments, but the plan reads every payment; filter %s on the base table (1 is card, 2 is cash), or count card or cash on the cube", paymentColumn)
}

const paymentColumn = "payment_type"

func (s *Scope) hasColumn(name string) bool {
	for i := range s.Tables {
		if _, ok := s.Tables[i].Column(name); ok {
			return true
		}
	}
	return false
}

var shareWords = regexp.MustCompile(`(?i)\b(share|percent|percentage|fraction|proportion|rate)\b`)

// CheckShareAsked refuses a plan for a question about a share that computes none: no share measure, no mean of a
// true/false column, and no groups whose shares of the total code computes.
func CheckShareAsked(text string, c *Checked) error {
	if !shareWords.MatchString(text) {
		return nil
	}
	for _, m := range c.Plan.Measures {
		kind, _ := measureKind(m.Measure)
		if kind == "share" || kind == "avg" || kind == "mean" {
			return nil
		}
	}
	if g := c.pinnedGroup(); g != "" {
		return refuse("the question asks for a share, but the plan pins its group %s to one value; group by it with no filter on it", g)
	}
	if len(c.Plan.Groups) > 0 && c.countLikeAny() {
		return nil
	}
	return refuse("the question asks for a share, but the plan computes none; use share:<a>/<b>, or group by the column and measure rows")
}

func (c *Checked) countLikeAny() bool {
	for _, m := range c.Plan.Measures {
		if c.countLike(m) {
			return true
		}
	}
	return false
}

// DefaultText is the answer text code writes when the model's words fail the check: one line per group.
func DefaultText(c *Checked, r *Result) string {
	var lines []string
	if len(c.Plan.Groups) == 0 && len(r.Groups) > 0 {
		subject := c.subjectText(BuildPhrases(c, BuildNumbers(c, r)))
		for _, m := range c.Plan.Measures {
			lines = append(lines, c.oneLine(m, subject))
		}
	}
	for i, g := range r.Groups {
		if len(c.Plan.Groups) == 0 || i >= 10 {
			break
		}
		lines = append(lines, c.groupLine(g))
	}
	for _, m := range c.Plan.Measures {
		if _, ok := r.Total.value(m.Name); ok && len(c.Plan.Groups) > 0 {
			lines = append(lines, fmt.Sprintf("In all: {total_%s}.", m.Name))
		}
	}
	if len(r.Groups) == 0 {
		lines = append(lines, "No group holds enough rows to show.")
	}
	return strings.Join(lines, " ")
}

// oneLine is the sentence of one measure with no groups and what it counted: "There were {rides} in {month_2012_05}."
// or "The mean fare amount in {month_2012_02} was {mean_fare}.".
// groupLine is one group's line of the default text: its values, then its measures; a group with no value is said by
// its measures' phrases, which name it.
func (c *Checked) groupLine(g Group) string {
	var ms []string
	for _, m := range c.Plan.Measures {
		ms = append(ms, "{"+numberName(m.Name, g.Keys)+"}")
	}
	if c.blank && len(g.Keys) == 1 && blankKey(g.Keys[0]) {
		return capitalize(strings.Join(ms, ", ")) + "."
	}
	return fmt.Sprintf("%s: %s.", keyText(g.Keys), strings.Join(ms, ", "))
}

// keyText is a group's values in words, with an empty value read as no value.
func keyText(keys []string) string {
	out := make([]string, len(keys))
	for i, k := range keys {
		out[i] = k
		if blankKey(k) {
			out[i] = BlankWords
		}
	}
	return strings.Join(out, ", ")
}

// BlankWords name a group whose column holds no value.
const BlankWords = "no value"

func (c *Checked) oneLine(m Measure, subject string) string {
	if c.countLike(m) {
		return fmt.Sprintf("There were {%s}%s.", m.Name, subject)
	}
	if strings.Contains(subject, ",") {
		subject += ","
	}
	return fmt.Sprintf("%s%s was {%s}.", capitalize(c.oneMeasureWords(m)), subject, m.Name)
}

func (g *Group) value(name string) (float64, bool) {
	if g == nil {
		return 0, false
	}
	v, ok := g.Values[name]
	return v, ok
}

func capitalize(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// flagValue reads a filter on a yes-or-no column, a column of at most two values, as yes or no: "churned is 1" is a
// code, "churned is yes" is words. ok is false for any other column or value.
func (c *Checked) flagValue(f Filter) (yes, ok bool) {
	col, found := c.Table.Column(c.realColumn(f))
	if !found || col.Distinct > 2 || col.Distinct < 1 {
		return false, false
	}
	switch strings.ToLower(valueText(f.Value)) {
	case "1", "true", "y", "yes":
		return true, true
	case "0", "false", "n", "no":
		return false, true
	}
	return false, false
}
