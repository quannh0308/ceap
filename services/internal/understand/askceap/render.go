package askceap

import (
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// Query is the SQL a checked plan runs: the answer, the total with no groups, the count of hidden groups and the
// digests of a quantile.
type Query struct {
	SQL     string `json:"sql"`
	Total   string `json:"total,omitempty"`
	Hidden  string `json:"hidden,omitempty"`
	Digests string `json:"digests,omitempty"`
	Kept    string `json:"kept,omitempty"`
}

// RowsName is the result column that holds each group's row count, for the small-group rule in code.
const RowsName = "_rows"

func lit(s string) string { return "'" + strings.ReplaceAll(s, "'", "''") + "'" }

func quote(s string) string { return `"` + strings.ReplaceAll(s, `"`, `""`) + `"` }

// Render writes the SQL of a checked plan. Every SQL filters one version, a cube SQL one grain, and on a table whose
// rows belong to people every SQL keeps only groups of at least cube.MinCellRows rows.
func Render(c *Checked) Query {
	q := Query{SQL: c.renderSelect(c.Plan.Groups, c.Plan.Order, c.readLimit())}
	if len(c.Plan.Groups) > 0 {
		q.Total = c.renderSelect(nil, nil, 1)
	}
	q.Hidden = c.renderHidden()
	if c.hasQuantile() {
		q.Digests = c.renderDigests()
	}
	q.Kept = c.renderKept()
	return q
}

// renderKept counts the rows a mean leaves out with no groups: on a cube its rows less the clean values it averages,
// on a base table the rows of its filters that the clean rules drop.
func (c *Checked) renderKept() string {
	for _, m := range c.Plan.Measures {
		if !c.overCleanValues(m) {
			continue
		}
		if !c.Table.Cube {
			return fmt.Sprintf("SELECT COUNT(*) - count_if(%s) AS left_out FROM %s WHERE %s LIMIT 1", c.Table.Rules, c.from(), c.filtersWhere())
		}
		_, args := measureKind(m.Measure)
		return fmt.Sprintf("SELECT %s - %s AS left_out FROM %s WHERE %s LIMIT 1", c.rowsExpr(), cubeCount(args[0]), c.from(), c.where())
	}
	return ""
}

// overCleanValues says whether a measure reads only the clean values of its column: a cube mean, quantile or total,
// whose sums keep the clean rows only, or a base-table mean, quantile, count or total under clean rules, which leave
// rows such as refunds out.
func (c *Checked) overCleanValues(m Measure) bool {
	kind, _ := measureKind(m.Measure)
	if c.Table.Cube {
		return kind == "mean" || kind == "quantile" || kind == "sum"
	}
	counted := kind == "count" || kind == "sum" || kind == KindPeople || kind == KindDistinct || kind == "share"
	return c.Table.Rules != "" && (kind == "avg" || kind == "approx_percentile" || counted)
}

// readLimit is the plan's limit and two rows more for a grouped plan: one more when a blank group is among the shown
// ones, so a top-N still names N groups that hold a value, and one more so code can say when more groups exist. A plan
// ranked by a measure reads up to MaxLimit rows, so the groups tied with the last one shown are shown too.
func (c *Checked) readLimit() int {
	if len(c.Plan.Groups) == 0 {
		return c.Plan.Limit
	}
	if c.ranked() {
		return MaxLimit
	}
	return min(c.Plan.Limit+2, MaxLimit)
}

func (c *Checked) hasQuantile() bool {
	for _, m := range c.Plan.Measures {
		if k, _ := measureKind(m.Measure); k == "quantile" {
			return true
		}
	}
	return false
}

func (c *Checked) renderSelect(groups []string, order []Order, limit int) string {
	sel := c.groupExprs(groups)
	for _, m := range c.Plan.Measures {
		sel = append(sel, c.measureExprs(m)...)
	}
	sel = append(sel, c.rowsExpr()+" AS "+quote(RowsName))
	sqlText := "SELECT " + strings.Join(sel, ", ") + " FROM " + c.from() + " WHERE " + c.where()
	if len(groups) > 0 {
		sqlText += " GROUP BY " + positions(len(groups))
	}
	sqlText += fmt.Sprintf(" HAVING %s >= %d", c.rowsExpr(), c.minRows())
	sqlText += c.orderBy(groups, order)
	return sqlText + fmt.Sprintf(" LIMIT %d", limit)
}

// renderHidden counts the groups under cube.MinCellRows rows that hold any row, so an empty answer can tell a group
// too small to show from a query that found nothing.
func (c *Checked) renderHidden() string {
	if c.Table.PeopleFree {
		return ""
	}
	inner := "SELECT " + strings.Join(append(c.groupExprs(c.Plan.Groups), c.rowsExpr()+" AS r"), ", ") + " FROM " + c.from() + " WHERE " + c.where()
	if len(c.Plan.Groups) > 0 {
		inner += " GROUP BY " + positions(len(c.Plan.Groups))
	}
	return fmt.Sprintf("SELECT count(*) AS hidden FROM (%s) WHERE r > 0 AND r < %d LIMIT 1", inner, cube.MinCellRows)
}

func (c *Checked) renderDigests() string {
	var col string
	for _, m := range c.Plan.Measures {
		if k, args := measureKind(m.Measure); k == "quantile" {
			col = args[0]
		}
	}
	keys := c.groupExprs(c.Plan.Groups)
	sel := append(slices.Clone(keys), "u.x.m", "sum(u.x.w)")
	return fmt.Sprintf("SELECT %s FROM %s CROSS JOIN UNNEST(element_at(c.digests, %s)) AS u(x) WHERE %s GROUP BY %s LIMIT 100000",
		strings.Join(sel, ", "), c.from(), lit(col), c.where(), positions(len(keys)+1))
}

func positions(n int) string {
	out := make([]string, n)
	for i := range out {
		out[i] = strconv.Itoa(i + 1)
	}
	return strings.Join(out, ", ")
}

// minRows is the fewest rows a group shows: cube.MinCellRows on a table whose rows belong to people, else 1, which
// keeps a query that found nothing from showing a zero.
func (c *Checked) minRows() int {
	if c.Table.PeopleFree {
		return 1
	}
	return cube.MinCellRows
}

func (c *Checked) rowsExpr() string {
	if c.Table.Cube {
		return `sum(c."rows")`
	}
	return "COUNT(*)"
}

func (c *Checked) from() string {
	t := quote(c.Table.Name) + " c"
	if c.Lookup != nil {
		return t + " " + joinSQL(c.Lookup, "z")
	}
	for _, i := range c.usedLinks() {
		t += " " + joinSQL(&c.Table.Links[i], linkAlias(i))
	}
	return t
}

// joinSQL joins one lookup or link, one row per key, by its alias.
func joinSQL(l *Lookup, alias string) string {
	cols := make([]string, 0, len(l.Columns))
	for _, col := range l.Columns {
		if !col.Hidden {
			cols = append(cols, fmt.Sprintf("max(%s) AS %s", quote(strings.TrimPrefix(col.Name, l.Prefix)), quote(col.Name)))
		}
	}
	z := fmt.Sprintf("SELECT %s AS k, %s FROM %s WHERE _dataset_version = %d GROUP BY 1", l.Key, strings.Join(cols, ", "), quote("ds_"+l.Dataset), l.Version)
	return fmt.Sprintf("JOIN (%s) %s ON c.%s = %s.k", z, alias, l.On, alias)
}

func (c *Checked) where() string {
	parts := []string{fmt.Sprintf("c._dataset_version = %d", c.Table.Version)}
	if c.Table.Cube {
		parts = append(parts, "c.grain = "+lit(c.Grain.Name))
	} else if c.Table.Rules != "" {
		parts = append(parts, "("+c.Table.Rules+")")
	}
	return strings.Join(append(parts, c.filterParts()...), " AND ")
}

// filtersWhere is a base table's version and filters without its clean rules.
func (c *Checked) filtersWhere() string {
	return strings.Join(append([]string{fmt.Sprintf("c._dataset_version = %d", c.Table.Version)}, c.filterParts()...), " AND ")
}

func (c *Checked) filterParts() []string {
	parts := make([]string, 0, len(c.Plan.Filters))
	share := c.shareColumn()
	for _, f := range c.Plan.Filters {
		if share == "" || f.Column != share {
			parts = append(parts, c.filterSQL(f))
		}
	}
	return parts
}

// shareHits is the condition of the rows a base-table share counts: its filters on the share column.
func (c *Checked) shareHits() string {
	var parts []string
	for _, f := range c.Plan.Filters {
		if f.Column == c.shareColumn() {
			parts = append(parts, c.filterSQL(f))
		}
	}
	return strings.Join(parts, " AND ")
}

func (c *Checked) orderBy(groups []string, order []Order) string {
	if len(groups) == 0 {
		return ""
	}
	if len(order) == 0 {
		return " ORDER BY " + positions(len(groups))
	}
	parts := make([]string, 0, len(order))
	for _, o := range order {
		dir := ""
		if o.Desc {
			dir = " DESC"
		}
		parts = append(parts, c.orderExpr(o.Column)+dir)
	}
	return " ORDER BY " + strings.Join(parts, ", ")
}

func (c *Checked) orderExpr(name string) string {
	for _, m := range c.Plan.Measures {
		if kind, args := measureKind(m.Measure); m.Name == name && kind == "share" && c.Table.Cube {
			return fmt.Sprintf("CAST(%s AS double) / nullif(%s, 0)", cubeCountExpr(args[0]), cubeCountExpr(args[1]))
		}
		if kind, _ := measureKind(m.Measure); m.Name == name && kind == "share" {
			return fmt.Sprintf("CAST(count_if(%s) AS double) / nullif(COUNT(*), 0)", c.shareHits())
		}
		if kind, args := measureKind(m.Measure); m.Name == name && kind == KindDerived && c.Table.Cube {
			return c.derivedOrder(args[0])
		}
	}
	return quote(name)
}

func (c *Checked) groupExprs(groups []string) []string {
	out := make([]string, 0, len(groups))
	for _, g := range groups {
		out = append(out, c.columnExpr(g)+" AS "+quote(g))
	}
	return out
}

// columnExpr is how SQL reads a plan column: a cube key, year cut from month or day, a lookup column or a base column.
func (c *Checked) columnExpr(name string) string {
	if _, column, ok := lookupColumn(name); ok {
		return "z." + quote(column)
	}
	if !c.Table.Cube {
		return c.baseColumnExpr(name)
	}
	if name == GroupYear {
		key := "day"
		for _, k := range c.Grain.Keys {
			if k == "month" {
				key = "month"
			}
		}
		return "substr(c." + key + ", 1, 4)"
	}
	return "c." + name
}

func (c *Checked) baseColumnExpr(name string) string {
	cut, column, ok := timeCut(name)
	if !ok {
		return c.tableOf(name) + quote(name)
	}
	t := c.timestamp(column, c.tableOf(column)+quote(column))
	switch cut {
	case "hour":
		return "hour(" + t + ")"
	case "day":
		return "date_format(" + t + ", '%Y-%m-%d')"
	case "month":
		return "date_format(" + t + ", '%Y-%m')"
	}
	return "date_format(" + t + ", '%Y')"
}

// tableOf is the alias a base-table column is read from: its link's alias for a borrowed column, else c.
func (c *Checked) tableOf(column string) string {
	if _, alias, ok := c.Table.linkOf(column); ok {
		return alias + "."
	}
	return "c."
}

// usedLinks are the links whose columns a base-table plan names, by their index.
func (c *Checked) usedLinks() []int {
	if c.Table.Cube || len(c.Table.Links) == 0 {
		return nil
	}
	names := c.namedColumns()
	var out []int
	for i := range c.Table.Links {
		if slices.ContainsFunc(names, func(n string) bool { l, _, ok := c.Table.linkOf(n); return ok && l == &c.Table.Links[i] }) {
			out = append(out, i)
		}
	}
	return out
}

// namedColumns are the columns a base-table plan groups, filters, compares and measures, with time cuts read as their
// column.
func (c *Checked) namedColumns() []string {
	names := append(slices.Clone(c.Plan.Groups), filterColumns(c.Plan.Filters)...)
	for _, m := range c.Plan.Measures {
		names = append(names, m.Column)
	}
	for _, f := range c.Plan.Filters {
		if other, ok := otherColumnOf(f); ok {
			names = append(names, other)
		}
	}
	for i, n := range names {
		if _, column, ok := timeCut(n); ok {
			names[i] = column
		}
	}
	return names
}

func (c *Checked) measureExprs(m Measure) []string {
	if kind, _ := measureKind(m.Measure); kind == "share" && !c.Table.Cube {
		return []string{"count_if(" + c.shareHits() + ") AS " + quote(m.Name+"__a"), "COUNT(*) AS " + quote(m.Name+"__b")}
	}
	if !c.Table.Cube {
		return []string{c.baseMeasure(m) + " AS " + quote(m.Name)}
	}
	kind, args := measureKind(m.Measure)
	switch kind {
	case "sum":
		return []string{cubeSum(args[0]) + " AS " + quote(m.Name)}
	case "mean":
		return []string{fmt.Sprintf("%s / nullif(%s, 0) AS %s", cubeSum(args[0]), cubeCount(args[0]), quote(m.Name))}
	case "share":
		return []string{cubeCountExpr(args[0]) + " AS " + quote(m.Name+"__a"), cubeCountExpr(args[1]) + " AS " + quote(m.Name+"__b")}
	case "quantile":
		return nil
	case KindDerived:
		return c.derivedExprs(m, args[0])
	}
	return []string{fmt.Sprintf("sum(c.%s) AS %s", quote(m.Measure), quote(m.Name))}
}

func cubeCountExpr(m string) string {
	if kind, args := measureKind(m); kind == "sum" {
		return cubeSum(args[0])
	}
	return "sum(c." + quote(m) + ")"
}

func cubeSum(m string) string { return "sum(coalesce(element_at(c.sums, " + lit(m) + "), 0))" }

func cubeCount(m string) string { return "sum(coalesce(element_at(c.counts, " + lit(m) + "), 0))" }

func (c *Checked) baseMeasure(m Measure) string {
	kind, args := measureKind(m.Measure)
	col := c.tableOf(m.Column) + quote(m.Column)
	switch kind {
	case KindPeople:
		return "COUNT(DISTINCT c." + quote(c.Table.People) + ")"
	case KindDistinct:
		if _, _, ok := timeCut(args[0]); ok {
			return "COUNT(DISTINCT " + c.baseColumnExpr(args[0]) + ")"
		}
		return "COUNT(DISTINCT c." + quote(args[0]) + ")"
	case "count":
		if m.Column == "" {
			return "COUNT(*)"
		}
		return "COUNT(" + col + ")"
	case "approx_percentile":
		return fmt.Sprintf("approx_percentile(CAST(%s AS double), %s)", col, args[0])
	case "avg":
		return "avg(CAST(" + col + " AS double))"
	case "sum":
		return "sum(CAST(" + col + " AS double))"
	}
	return kind + "(" + col + ")"
}

func (c *Checked) filterSQL(f Filter) string {
	expr := c.columnExpr(f.Column)
	if other, ok := otherColumnOf(f); ok {
		return fmt.Sprintf("%s %s %s", c.comparable(f.Column, expr), f.Op, c.comparable(other, c.columnExpr(other)))
	}
	if col, ok := c.Table.Column(f.Column); ok && col.Time && !c.Table.Cube {
		expr = timeText(expr, c.timestamp(f.Column, expr), f.Value)
	}
	switch f.Op {
	case OpContains:
		return fmt.Sprintf("strpos(CAST(%s AS varchar), %s) > 0", expr, sqlValue(f.Value))
	case "in":
		vals := []string{}
		for _, v := range f.Value.([]any) {
			vals = append(vals, sqlValue(v))
		}
		return expr + " IN (" + strings.Join(vals, ", ") + ")"
	case "between":
		vals := f.Value.([]any)
		return fmt.Sprintf("%s BETWEEN %s AND %s", expr, sqlValue(vals[0]), sqlValue(vals[1]))
	}
	return fmt.Sprintf("%s %s %s", expr, f.Op, sqlValue(f.Value))
}

// comparable is a column's expression as one side of a column-to-column comparison: a time column as a timestamp.
func (c *Checked) comparable(name, expr string) string {
	if col, ok := c.Table.Column(name); ok && col.Time {
		return c.timestamp(name, expr)
	}
	return expr
}

// timestamp is a time column's expression as a timestamp: a yyyymmdd number is parsed as a day.
func (c *Checked) timestamp(column, expr string) string {
	if col, ok := c.Table.Column(column); ok && col.DayNumber {
		return "try(date_parse(CAST(" + expr + " AS varchar), '%Y%m%d'))"
	}
	return "try(CAST(" + expr + " AS timestamp))"
}

// timeText compares a raw time column, as the timestamp ts, as text cut to its value's own length: a year, a month or
// a day. A value of another length compares the raw column.
func timeText(expr, ts string, v any) string {
	first := v
	if list, ok := v.([]any); ok && len(list) > 0 {
		first = list[0]
	}
	cut := map[int]string{4: "%Y", 7: "%Y-%m", 10: "%Y-%m-%d"}[len(fmt.Sprint(first))]
	if cut == "" {
		return expr
	}
	return "date_format(" + ts + ", '" + cut + "')"
}

func sqlValue(v any) string {
	if b, ok := v.(bool); ok {
		return strings.ToUpper(strconv.FormatBool(b))
	}
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return lit(fmt.Sprint(v))
}
