package askceap

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// KindDistinct counts the distinct values of an id column, such as the invoices of an invoice-line table.
const KindDistinct = "distinct"

var idSuffix = regexp.MustCompile(`(?i)(_id|_no|_number|_num|_code|id|no)$`)

var countNameFiller = map[string]bool{"count": true, "distinct": true, "unique": true, "number": true, "num": true, "of": true,
	"total": true, "n": true, "how": true, "many": true, "all": true}

// idColumnOf is the id column a count's name counts the distinct values of: invoices on a table with an invoice
// column that repeats over its rows, or customers on one with a customer_unique_id: of the columns so named, the one
// with the fewest values, when it holds more values than a category and fewer than the table has rows.
func (t *Table) idColumnOf(name string) (string, bool) {
	var nouns []string
	for _, w := range strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r == '_' || r == ' ' }) {
		if !countNameFiller[w] {
			nouns = append(nouns, singular(w))
		}
	}
	if len(nouns) != 1 || t.Rows <= 0 {
		return "", false
	}
	best, fewest := "", t.Rows
	for _, col := range t.Columns {
		base := strings.TrimSuffix(strings.TrimSuffix(strings.ToLower(idSuffix.ReplaceAllString(col.Name, "")), "_"), "_unique")
		if base == nouns[0] && col.Distinct > MaxValues && col.Distinct < fewest && !col.Time {
			best, fewest = col.Name, col.Distinct
		}
	}
	return best, best != ""
}

// foldDistinctIDs reads a base-table count named for a thing an id column holds, such as invoices, as a count of
// distinct ids: an invoice spans many lines, so its rows are not its invoices.
func (c *Checked) foldDistinctIDs(m *Measure) bool {
	kind, _ := measureKind(m.Measure)
	if kind != "count" && kind != KindPeople {
		return false
	}
	id, ok := c.Table.idColumnOf(m.Name)
	if !ok && m.Column != "" {
		id, ok = c.Table.idColumnOf(m.Column)
	}
	if !ok && slices.ContainsFunc(countOnly(c.Table), func(col Column) bool { return col.Name == m.Column }) {
		id, ok = m.Column, true
	}
	if !ok || kind == KindPeople && c.Table.People != "" {
		return false
	}
	m.Measure, m.Column = KindDistinct+":"+id, ""
	return true
}

// foldFlagShare reads a share of a 0/1 column, which the model often writes with a filter on the column that keeps
// its true value, as the mean of the column with no filter on it: the share of payments that were fraud is the mean of
// is_fraud. A filter that keeps false, or both values, is left for the check to refuse.
func (c *Checked) foldFlagShare() {
	if c.Table.Cube || len(c.Plan.Measures) != 1 {
		return
	}
	m := &c.Plan.Measures[0]
	if kind, _ := measureKind(m.Measure); kind != "share" {
		return
	}
	col, ok := c.Table.Column(m.Column)
	if !ok || !col.Flag() {
		return
	}
	for _, f := range c.Plan.Filters {
		if f.Column != col.Name {
			continue
		}
		vals := filterValues(f)
		if f.Op != "=" && f.Op != "in" || len(vals) != 1 || !trueValue(vals[0]) {
			return
		}
	}
	m.Measure = "avg"
	c.Plan.Filters = slices.DeleteFunc(slices.Clone(c.Plan.Filters), func(f Filter) bool { return f.Column == col.Name })
}

// foldFlagSum reads the total of a 0/1 column as a count of the rows it marks: the total churned is the count of
// subscribers whose churned is 1, so the answer says 400 subscribers, not 400.00. A filter that keeps the column's
// other value is left as it is.
func (c *Checked) foldFlagSum() {
	if c.Table.Cube || len(c.Plan.Measures) != 1 {
		return
	}
	m := &c.Plan.Measures[0]
	if kind, _ := measureKind(m.Measure); kind != "sum" {
		return
	}
	col, ok := c.Table.Column(m.Column)
	if !ok || !col.Flag() {
		return
	}
	held := false
	for _, f := range c.Plan.Filters {
		if f.Column != col.Name {
			continue
		}
		vals := filterValues(f)
		if f.Op != "=" && f.Op != "in" || len(vals) != 1 || !trueValue(vals[0]) {
			return
		}
		held = true
	}
	if !held {
		var v any = 1.0
		if col.Bool() {
			v = true
		}
		c.Plan.Filters = append(slices.Clone(c.Plan.Filters), Filter{Column: col.Name, Op: "=", Value: v})
	}
	m.Measure, m.Column = "count", ""
}

// foldGroupShare reads a cube share whose numerator is no count the grain keeps, or is its own denominator, with one
// filter that holds a key to a value, as the share of that value among all rows: "what share of log lines are WARN"
// groups by the level and counts rows, and code computes each level's share of the total.
func (c *Checked) foldGroupShare() {
	if !c.Table.Cube || c.Grain.ByKind || len(c.Plan.Measures) != 1 || len(c.Plan.Groups) > 1 {
		return
	}
	m := &c.Plan.Measures[0]
	kind, args := measureKind(m.Measure)
	if kind != "share" || len(args) != 2 || args[1] != "rows" || args[0] != "rows" && c.keptCount(args[0]) {
		return
	}
	held := -1
	for i, f := range c.Plan.Filters {
		if f.Op != "=" || !c.isKey(f.Column) || slices.Contains([]string{"month", "day", "hour", GroupYear}, f.Column) {
			continue
		}
		if held >= 0 {
			return
		}
		held = i
	}
	if held < 0 || len(c.Plan.Groups) == 1 && c.Plan.Groups[0] != c.Plan.Filters[held].Column {
		return
	}
	m.Name, m.Measure = "rows", "rows"
	c.Plan.Groups = []string{c.Plan.Filters[held].Column}
	c.Plan.Filters = slices.Delete(slices.Clone(c.Plan.Filters), held, held+1)
	c.Plan.Order = []Order{{Column: m.Name, Desc: true}}
	c.Plan.Limit = max(c.Plan.Limit, 10)
}

// foldSameMeasures drops a measure that reads what an earlier one reads under another name: "trips with an airport
// fee" and "total trips" both counting rows are one count, so the answer does not list each group's count twice.
func (c *Checked) foldSameMeasures() {
	var out []Measure
	twin := map[string]string{}
	for _, m := range c.Plan.Measures {
		i := slices.IndexFunc(out, func(o Measure) bool { return o.Measure == m.Measure && o.Column == m.Column })
		if i < 0 {
			out = append(out, m)
			continue
		}
		twin[m.Name] = out[i].Name
	}
	if len(twin) == 0 {
		return
	}
	c.Plan.Order = slices.Clone(c.Plan.Order)
	for i := range c.Plan.Order {
		if t, ok := twin[c.Plan.Order[i].Column]; ok {
			c.Plan.Order[i].Column = t
		}
	}
	c.Plan.Measures = out
}

// foldLimit reads a limit of 0 on a plan with no groups as 1: it returns one row either way.
func (c *Checked) foldLimit() {
	if c.Plan.Limit == 0 && len(c.Plan.Groups) == 0 {
		c.Plan.Limit = 1
	}
}

// foldYearOfMonth drops a year filter that a month filter on the same time already holds: "in November 2011" read as
// month 2011-11 and year 2011 is the month alone, so the answer does not say "in November 2011 and 2011".
func (c *Checked) foldYearOfMonth() {
	months := map[string]string{}
	for _, f := range c.Plan.Filters {
		if col, ok := strings.CutPrefix(f.Column, "month"); ok && f.Op == "=" && (col == "" || col[0] == ':') {
			if m := monthYear.FindString(fmt.Sprint(f.Value)); m != "" {
				months[col] = m
			}
		}
	}
	c.Plan.Filters = slices.DeleteFunc(slices.Clone(c.Plan.Filters), func(f Filter) bool {
		col, ok := strings.CutPrefix(f.Column, "year")
		y, held := months[col]
		return ok && held && f.Op == "=" && fmt.Sprint(f.Value) == y && (col == "" || col[0] == ':')
	})
}

// foldMonthOfDays reads a cube filter on one month, on a grain that keeps days but no month, as the days of that month:
// "which day of January 2024" on the day grain filters day between 2024-01-01 and 2024-01-31.
func (c *Checked) foldMonthOfDays() {
	g, ok := c.Table.grain(c.Plan.Grain)
	if !c.Table.Cube || !ok || !slices.Contains(g.Keys, "day") || slices.Contains(g.Keys, "month") || slices.Contains(c.Plan.Groups, "month") {
		return
	}
	c.Plan.Filters = slices.Clone(c.Plan.Filters)
	for i := range c.Plan.Filters {
		f := &c.Plan.Filters[i]
		vals := filterValues(*f)
		if f.Column != "month" || len(vals) == 0 || len(vals) > 2 || f.Op != "=" && f.Op != "between" && (f.Op != "in" || len(vals) != 1) {
			continue
		}
		from, errFrom := time.Parse("2006-01", vals[0])
		to, errTo := time.Parse("2006-01", vals[len(vals)-1])
		if errFrom != nil || errTo != nil {
			continue
		}
		f.Column, f.Op, f.Value = "day", "between", []any{from.Format(time.DateOnly), to.AddDate(0, 1, -1).Format(time.DateOnly)}
	}
}

// foldOneValueGroup drops a group whose column a filter holds to one value: "by month" over February 2012 alone is
// one group, so the answer is the total, with its clean-rules note in its own sentence.
func (c *Checked) foldOneValueGroup() {
	c.Plan.Groups = slices.DeleteFunc(slices.Clone(c.Plan.Groups), func(g string) bool {
		return g != "kind" && slices.ContainsFunc(c.Plan.Filters, func(f Filter) bool { return f.Column == g && oneValue(f) })
	})
}

func oneValue(f Filter) bool {
	vals, list := f.Value.([]any)
	switch {
	case f.Op == "=":
		return true
	case f.Op == "in" && list && len(vals) == 1, f.Op == "between" && list && len(vals) == 2 && fmt.Sprint(vals[0]) == fmt.Sprint(vals[1]):
		return true
	}
	return false
}

var monthYear = regexp.MustCompile(`^(19|20)\d{2}`)

var cubeTimeKeys = []string{"year", "month", "day", "hour"}

// foldByValueToBase moves a by_value cube plan that asks for a sum or a mean, which that grain does not keep, to the
// cube's base table with the kind and band filters as a filter on the column: the mean tip on card rides is the mean
// of tip_amount where payment_type = 1. Any part it cannot move leaves the plan as it is, for the check to refuse.
func foldByValueToBase(s *Scope, p Plan) Plan {
	cubeT, ok := s.table(p.Table)
	if !ok || !cubeT.Cube || p.Grain != GrainByValue || len(p.Groups) > 0 || p.Join != "" {
		return p
	}
	base := s.baseOf(cubeT)
	if base == nil {
		return p
	}
	measures, ok := baseMeasures(base, p.Measures)
	if !ok {
		return p
	}
	filters, ok := baseFilters(cubeT, base, p.Filters)
	if !ok {
		return p
	}
	for i := range measures {
		if measures[i].Measure == "share" {
			measures[i].Column = kindOf(p.Filters)
		}
	}
	return Plan{Table: base.Name, Measures: measures, Filters: filters, Limit: p.Limit, Order: p.Order}
}

func kindOf(fs []Filter) string {
	for _, f := range fs {
		if f.Column == "kind" {
			s, _ := f.Value.(string)
			return s
		}
	}
	return ""
}

// baseMeasures are a by_value plan's measures on the base table, when at least one is a sum or a mean.
func baseMeasures(base *Table, ms []Measure) ([]Measure, bool) {
	var out []Measure
	moved := false
	for _, m := range ms {
		kind, args := measureKind(m.Measure)
		switch {
		case (kind == "mean" || kind == "sum") && hasColumn(base, args[0]):
			out = append(out, Measure{Name: m.Name, Measure: map[string]string{"mean": "avg", "sum": "sum"}[kind], Column: args[0]})
			moved = true
		case m.Measure == "rows":
			out = append(out, Measure{Name: m.Name, Measure: "count"})
		case len(ms) == 1 && kind == "share" && (args[0] == "rows" || args[0] == "clean_rows") && args[1] == "rows":
			out = append(out, Measure{Name: m.Name, Measure: "share"})
			moved = true
		default:
			return nil, false
		}
	}
	return out, moved
}

// baseFilters are a by_value plan's filters on the base table: kind and band as one filter on the kind's column, and
// a time key on the column the cube cuts its time from.
func baseFilters(cubeT, base *Table, fs []Filter) ([]Filter, bool) {
	kind := kindOf(fs)
	if !hasColumn(base, kind) {
		return nil, false
	}
	var out []Filter
	for _, f := range fs {
		switch {
		case f.Column == "kind":
		case f.Column == "band":
			out = append(out, Filter{Column: kind, Op: f.Op, Value: f.Value})
		case slices.Contains(cubeTimeKeys, f.Column) && hasColumn(base, cubeT.Time):
			out = append(out, Filter{Column: f.Column + ":" + cubeT.Time, Op: f.Op, Value: f.Value})
		default:
			return nil, false
		}
	}
	return out, true
}

func hasColumn(t *Table, name string) bool {
	_, ok := t.Column(name)
	return ok && name != ""
}

// baseOf is the base table of a cube: the scope's table of the same dataset that is not a cube.
func (s *Scope) baseOf(cubeT *Table) *Table {
	for i := range s.Tables {
		if t := &s.Tables[i]; !t.Cube && t.Dataset == cubeT.Dataset {
			return t
		}
	}
	return nil
}

// idNoun words an id column as the things it counts: invoice_no reads invoices.
func idNoun(column string) string {
	w := strings.ReplaceAll(strings.TrimSuffix(strings.ToLower(idSuffix.ReplaceAllString(column, "")), "_"), "_", " ")
	if strings.HasSuffix(w, "s") {
		return w
	}
	return w + "s"
}

func trueValue(v string) bool {
	switch strings.ToLower(strings.TrimSuffix(v, ".0")) {
	case "1", "true", "yes":
		return true
	}
	return false
}

// valueText writes a filter value as a person reads it: a whole number such as 20230101 in full, never as 2.0230101e+07.
func valueText(v any) string {
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return fmt.Sprint(v)
}

// minIDValues is the fewest values an id column holds: a zone id, not a small code such as a payment type.
const minIDValues = 50

// checkUnnamedIDs refuses a plan that filters a many-valued id column, such as a pickup zone id, on ids the question
// does not write: the model guessed which ids a place it named holds, and code cannot check the guess.
func (c *Checked) checkUnnamedIDs(text string) error {
	if c.Table.Cube {
		return nil
	}
	asked := map[string]bool{}
	for _, m := range askedNumber.FindAllStringSubmatch(text, -1) {
		asked[strings.TrimLeft(m[2], "0")] = true
	}
	for _, f := range c.Plan.Filters {
		col, ok := c.Table.Column(f.Column)
		if !ok || !col.Number() || col.Distinct < minIDValues || IsMerchantColumn(col.Name) || !strings.HasSuffix(strings.ToLower(col.Name), "id") {
			continue
		}
		for _, v := range filterValues(f) {
			if !asked[strings.TrimLeft(strings.TrimSuffix(v, ".0"), "0")] {
				return refuse("the plan filters %s on %s, an id the question does not write; CEAP cannot check which ids a name in the question means", col.Name, v)
			}
		}
	}
	return nil
}

// foldFlagKind moves a cube plan that filters the kind key on the name of a 0/1 column, such as kind =
// is_flagged_fraud on the type grain, to the base table with that column held to its true value: that grain's kind
// holds the transaction types, and a column's name is no type.
func foldFlagKind(s *Scope, p Plan) Plan {
	cubeT, ok := s.table(p.Table)
	if !ok || !cubeT.Cube || len(p.Groups) > 0 || p.Join != "" {
		return p
	}
	if g, ok := cubeT.grain(p.Grain); ok && g.ByKind {
		return p
	}
	base := s.baseOf(cubeT)
	if base == nil {
		return p
	}
	flag := ""
	var filters []Filter
	for _, f := range p.Filters {
		v, _ := f.Value.(string)
		col, known := base.Column(v)
		switch {
		case f.Column == "kind" && f.Op == "=" && slices.Contains(cubeT.ByValue, v) && known && col.Flag():
			flag = v
			filters = append(filters, Filter{Column: v, Op: "=", Value: flagTrue(col)})
		case !moveTimeKey(cubeT, base, f, &filters):
			return p
		}
	}
	measures, ok := flagMeasures(p.Measures, flag, cubeT.Outcome)
	if flag == "" || !ok {
		return p
	}
	return Plan{Table: base.Name, Measures: measures, Filters: filters, Limit: p.Limit}
}

func flagTrue(col Column) any {
	if col.Bool() {
		return true
	}
	return 1.0
}

// flagMeasures are the counts of a flag plan on the base table: rows, and the label count when the flag is named for
// the label, as is_flagged_fraud is for fraud.
func flagMeasures(ms []Measure, flag, outcome string) ([]Measure, bool) {
	var out []Measure
	for _, m := range ms {
		switch {
		case m.Measure == "rows", m.Measure == "outcome" && outcome != "" && strings.Contains(flag, strings.ReplaceAll(outcome, " ", "_")):
			out = append(out, Measure{Name: m.Name, Measure: "count"})
		default:
			return nil, false
		}
	}
	return out, len(out) > 0
}

// moveTimeKey adds a cube's time key filter to a base-table plan as a cut of the column the cube cuts its time from.
func moveTimeKey(cubeT, base *Table, f Filter, out *[]Filter) bool {
	if !slices.Contains(cubeTimeKeys, f.Column) || !hasColumn(base, cubeT.Time) {
		return false
	}
	*out = append(*out, Filter{Column: f.Column + ":" + cubeT.Time, Op: f.Op, Value: f.Value})
	return true
}

// foldTemplateWord reads a log source filter on a word that is no source, such as source = DataNode where every line
// comes from HDFS.log, as the lines whose template holds the word, on the base table: DataNode names the component a
// template's event comes from.
func foldTemplateWord(s *Scope, p Plan) Plan {
	t, ok := s.table(p.Table)
	if !ok || len(p.Groups) > 0 || p.Join != "" {
		return p
	}
	cubeT, base := t, s.baseOf(t)
	if !t.Cube {
		cubeT, base = s.cubeOf(t), t
	}
	if cubeT == nil || base == nil || cubeT.Shape != cube.ShapeLog || !hasColumn(base, cmp.Or(cubeT.Keys["text"], cubeT.Keys["band"])) {
		return p
	}
	filters, ok := templateFilters(t, cubeT, base, p.Filters)
	if !ok {
		return p
	}
	measures := p.Measures
	if t.Cube {
		if measures, ok = rowCounts(p.Measures); !ok {
			return p
		}
	}
	return Plan{Table: base.Name, Measures: measures, Filters: filters, Limit: p.Limit, Order: p.Order}
}

// templateFilters are a log plan's filters on the base table, with a filter on a word that its column cannot hold,
// such as source = DataNode, as a template filter on the word; ok when there is such a word and every filter moves.
func templateFilters(t, cubeT, base *Table, fs []Filter) ([]Filter, bool) {
	template := cmp.Or(cubeT.Keys["text"], cubeT.Keys["band"])
	word := false
	var out []Filter
	for _, f := range fs {
		col, known := base.Column(f.Column)
		if t.Cube && (f.Column == "extra" || f.Column == "band") {
			col, known = base.Column(cubeT.Keys[f.Column])
		}
		switch {
		case known && col.Name != template && (notHeldWord(col, f) || col.Name == cubeT.Keys["band"] && f.Op == OpContains):
			out, word = append(out, Filter{Column: template, Op: OpContains, Value: f.Value}), true
		case !t.Cube:
			out = append(out, f)
		case f.Column == "kind" && hasColumn(base, cubeT.Keys["kind"]):
			out = append(out, Filter{Column: cubeT.Keys["kind"], Op: f.Op, Value: f.Value})
		case !moveTimeKey(cubeT, base, f, &out):
			return nil, false
		}
	}
	return out, word
}

// notHeldWord says whether a filter holds a text column to one word that none of its known values holds, as source
// = DataNode where every source is HDFS.log, or a word on a column that holds one value or none.
func notHeldWord(col Column, f Filter) bool {
	v, isText := f.Value.(string)
	if f.Op != "=" && f.Op != OpContains || !isText || v == "" || strings.ContainsAny(v, " ./") || col.Number() || col.Time {
		return false
	}
	if len(col.Values) == 0 {
		return col.Distinct <= 1
	}
	return !slices.ContainsFunc(col.Values, func(k string) bool { return strings.Contains(strings.ToLower(k), strings.ToLower(v)) })
}

func rowCounts(ms []Measure) ([]Measure, bool) {
	var out []Measure
	for _, m := range ms {
		if m.Measure != "rows" {
			return nil, false
		}
		out = append(out, Measure{Name: m.Name, Measure: "count"})
	}
	return out, len(out) > 0
}

// cubeOf is the cube of a base table: the scope's cube table of the same dataset.
func (s *Scope) cubeOf(base *Table) *Table {
	for i := range s.Tables {
		if t := &s.Tables[i]; t.Cube && t.Dataset == base.Dataset {
			return t
		}
	}
	return nil
}

var distinctWords = regexp.MustCompile(`(?i)\b(distinct|different|unique|separate|kinds? of|types? of)\b`)

// foldPlainCount reads a count of the distinct values of a number column, such as distinct amounts, as a count of
// rows when the question does not ask for distinct values: "transactions with an amount over 1,000,000" are rows.
func (c *Checked) foldPlainCount(text string) {
	if c.Table.Cube || distinctWords.MatchString(text) {
		return
	}
	c.Plan.Measures = slices.Clone(c.Plan.Measures)
	for i := range c.Plan.Measures {
		m := &c.Plan.Measures[i]
		kind, args := measureKind(m.Measure)
		if kind != KindDistinct {
			continue
		}
		col, ok := c.Table.Column(args[0])
		if ok && col.Number() && !idSuffix.MatchString(col.Name) {
			m.Measure, m.Column = "count", ""
		}
	}
}

var timeCountWords = regexp.MustCompile(`(?i)\b(?:how many|number of|count of|count the)\s+(?:\w+\s+)?(hours|days|months|years)\b`)

// foldTimeCount reads a count of rows by one time cut, when the question asks how many of those times there were, as
// the count of distinct times: "on how many days did it rain" is 123 days, not 123 groups of one row each.
func (c *Checked) foldTimeCount(text string) {
	m := timeCountWords.FindStringSubmatch(text)
	if c.Table.Cube || m == nil || len(c.Plan.Groups) != 1 || len(c.Plan.Measures) != 1 {
		return
	}
	cut, _, ok := timeCut(c.Plan.Groups[0])
	if kind, _ := measureKind(c.Plan.Measures[0].Measure); !ok || !strings.EqualFold(cut+"s", m[1]) || kind != "count" {
		return
	}
	c.Plan.Measures = []Measure{{Name: c.Plan.Measures[0].Name, Measure: KindDistinct + ":" + c.Plan.Groups[0]}}
	c.Plan.Groups, c.Plan.Order, c.Plan.Limit = nil, nil, 1
}

// FoldLinkedCount moves a count over a table that another table links to, such as products by category, to the table
// that links it when the question counts that table's rows: "which category has the most order lines" counts order
// lines, each with its product's category, not the products in each category.
func FoldLinkedCount(text string, s *Scope, p Plan) Plan {
	t, ok := s.table(p.Table)
	low := strings.ToLower(text)
	if !ok || t.Cube || len(p.Groups) == 0 || namesPlural(low, t.Noun) {
		return p
	}
	measures, ok := plainCounts(p.Measures)
	if !ok {
		return p
	}
	for i := range s.Tables {
		lines := &s.Tables[i]
		stem := strings.ToLower(strings.TrimSuffix(lines.Noun, "s"))
		if lines.Cube || lines == t || stem == "" || !strings.Contains(low, stem) || !lines.borrowsFrom(t.Dataset, p) {
			continue
		}
		return Plan{Table: lines.Name, Measures: measures, Groups: p.Groups, Filters: p.Filters, Order: p.Order, Limit: p.Limit}
	}
	return p
}

func namesPlural(low, noun string) bool {
	noun = strings.ToLower(strings.TrimSpace(noun))
	if noun == "" {
		return false
	}
	if !strings.HasSuffix(noun, "s") {
		noun += "s"
	}
	return regexp.MustCompile(`\b` + regexp.QuoteMeta(noun) + `\b`).MatchString(low)
}

func plainCounts(ms []Measure) ([]Measure, bool) {
	var out []Measure
	for _, m := range ms {
		if m.Measure != "count" {
			return nil, false
		}
		out = append(out, Measure{Name: m.Name, Measure: "count"})
	}
	return out, len(out) > 0
}

// borrowsFrom says whether every column a plan groups and filters on is one the table borrows from a link to dataset.
func (t *Table) borrowsFrom(dataset string, p Plan) bool {
	for _, n := range append(slices.Clone(p.Groups), filterColumns(p.Filters)...) {
		if _, column, ok := timeCut(n); ok {
			n = column
		}
		if l, _, ok := t.linkOf(n); !ok || l.Dataset != dataset {
			return false
		}
	}
	return true
}
