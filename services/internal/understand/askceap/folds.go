package askceap

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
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

// foldLimit reads a limit of 0 on a plan with no groups as 1: it returns one row either way.
func (c *Checked) foldLimit() {
	if c.Plan.Limit == 0 && len(c.Plan.Groups) == 0 {
		c.Plan.Limit = 1
	}
}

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
	return Plan{Table: base.Name, Measures: measures, Filters: filters, Limit: p.Limit, Order: p.Order}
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
		default:
			return nil, false
		}
	}
	return out, moved
}

// baseFilters are a by_value plan's filters on the base table: kind and band as one filter on the kind's column, and
// a time key on the column the cube cuts its time from.
func baseFilters(cubeT, base *Table, fs []Filter) ([]Filter, bool) {
	kind := ""
	for _, f := range fs {
		if f.Column == "kind" {
			kind, _ = f.Value.(string)
		}
	}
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
