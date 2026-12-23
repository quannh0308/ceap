package askceap

import (
	"math"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// Group is one result row: its group values and its measures by name.
type Group struct {
	Keys   []string           `json:"keys"`
	Values map[string]float64 `json:"values"`
	Rows   float64            `json:"rows"`
}

// Result is what a checked plan's SQL returned, with small groups already dropped.
type Result struct {
	Groups  []Group `json:"groups"`
	Total   *Group  `json:"total,omitempty"`
	Hidden  int     `json:"hidden"`
	Dropped int     `json:"dropped"`
	More    bool    `json:"more"`
	// LeftOut counts the rows of the plan's filter that the clean rules or an empty value leave out of a cube mean.
	LeftOut float64 `json:"leftOut,omitempty"`
}

// ReadRows reads the rows of the answer SQL by position: the groups, the measures, then the row count. A group under
// the table's floor is dropped here too, before any model sees it.
func ReadRows(c *Checked, rows [][]string) []Group {
	return readRows(c, rows[:min(len(rows), c.shownRows(rows))], len(c.Plan.Groups))
}

// MoreGroups says whether the answer SQL returned a group past the ones it shows.
func MoreGroups(c *Checked, rows [][]string) bool {
	return len(c.Plan.Groups) > 0 && len(rows) > c.shownRows(rows)
}

// shownRows is how many result rows an answer shows: the plan's limit, and one more when a group with no value is
// among them, so "which state had the most" names the blank group and the top state that holds a value.
func (c *Checked) shownRows(rows [][]string) int {
	n := c.Plan.Limit
	if len(c.Plan.Groups) == 0 || len(rows) <= n {
		return n
	}
	for _, r := range rows[:n] {
		if len(r) > 0 && blankKey(r[0]) {
			return c.withTies(rows, n+1)
		}
	}
	return c.withTies(rows, n)
}

// blankKey says whether a group value is empty, which an answer calls no value.
func blankKey(k string) bool { return strings.TrimSpace(k) == "" }

// ReadTotal reads the one row of the total SQL, which has no group columns.
func ReadTotal(c *Checked, rows [][]string) *Group {
	if g := readRows(c, rows, 0); len(g) > 0 {
		return &g[0]
	}
	return nil
}

func readRows(c *Checked, rows [][]string, groups int) []Group {
	out := []Group{}
	for _, r := range rows {
		g, ok := c.readRow(r, groups)
		if ok && g.Rows >= float64(c.minRows()) {
			out = append(out, g)
		}
	}
	return out
}

func (c *Checked) readRow(r []string, n int) (Group, bool) {
	if len(r) < n+1 {
		return Group{}, false
	}
	g := Group{Keys: slices.Clone(r[:n]), Values: map[string]float64{}}
	i := n
	for _, m := range c.Plan.Measures {
		kind, args := measureKind(m.Measure)
		switch {
		case kind == KindDerived && c.Table.Cube:
			readDerived(g, m.Name, args[0], r, i)
			i += 2
		case kind == "quantile" && c.Table.Cube:
			continue
		case kind == "share":
			a, b := number(r, i), number(r, i+1)
			i += 2
			if b > 0 {
				g.Values[m.Name] = a / b
				g.Values[HitsPrefix+m.Name], g.Values[BasePrefix+m.Name] = a, b
			}
		default:
			if v, ok := parse(r, i); ok {
				g.Values[m.Name] = v
			}
			i++
		}
	}
	g.Rows = number(r, i)
	c.addFlagCounts(&g)
	return g, true
}

// HitsPrefix and BasePrefix name the two counts behind a share: the rows that hold the outcome and the rows it is
// counted over, so that an answer says "39.7% (12,559 of 31,610 card payments)".
const (
	HitsPrefix = "hits_"
	BasePrefix = "base_"
	// PerCopyPrefix names a count divided by the copies of a log that repeats one window.
	PerCopyPrefix = "per_copy_"
	// LeftOutName counts the rows a cube mean leaves out: the clean rules and the empty values.
	LeftOutName = "left_out"
)

// addFlagCounts reads the counts behind the mean of a 0/1 column on a base table: the mean times the row count.
func (c *Checked) addFlagCounts(g *Group) {
	if c.Table.Cube || g.Rows <= 0 {
		return
	}
	for _, m := range c.Plan.Measures {
		kind, _ := measureKind(m.Measure)
		if v, ok := g.Values[m.Name]; ok && kind == "avg" && c.flagColumn(m.Column) {
			g.Values[HitsPrefix+m.Name], g.Values[BasePrefix+m.Name] = math.Round(v*g.Rows), g.Rows
		}
	}
}

func parse(r []string, i int) (float64, bool) {
	if i >= len(r) || r[i] == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(r[i], 64)
	return v, err == nil && !math.IsNaN(v) && !math.IsInf(v, 0)
}

func number(r []string, i int) float64 {
	v, _ := parse(r, i)
	return v
}

// AddQuantiles merges each group's digest rows in Go and reads the quantile of every quantile measure.
func AddQuantiles(c *Checked, groups []Group, rows [][]string) {
	n := len(c.Plan.Groups)
	by := map[string]cube.Centroids{}
	for _, r := range rows {
		if len(r) < n+2 {
			continue
		}
		m, w := number(r, n), number(r, n+1)
		if w > 0 {
			key := strings.Join(r[:n], "\x00")
			by[key] = append(by[key], cube.Centroid{M: m, W: w})
		}
	}
	for _, m := range c.Plan.Measures {
		kind, args := measureKind(m.Measure)
		if kind != "quantile" {
			continue
		}
		q, _ := strconv.ParseFloat(args[1], 64)
		for i := range groups {
			if v, ok := by[strings.Join(groups[i].Keys, "\x00")].Quantile(q); ok {
				groups[i].Values[m.Name] = v
			}
		}
	}
}

// Numbers are every number an answer may say, by name: each result value, each plan literal, and the difference and
// change between the first and last group when the answer compares two groups that differ in one key.
type Numbers map[string]float64

// BuildNumbers names the numbers of a result.
func BuildNumbers(c *Checked, r *Result) Numbers {
	n := Numbers{}
	c.blank = slices.ContainsFunc(r.Groups, func(g Group) bool { return len(g.Keys) == 1 && blankKey(g.Keys[0]) })
	for _, g := range r.Groups {
		addGroupNumbers(c, g, n)
		addKeyNumbers(c, g, n)
	}
	if r.Total != nil {
		for name, v := range r.Total.Values {
			n["total_"+name] = v
		}
		addShares(c, r, n)
	}
	addLiterals(c, n)
	addChanges(c, r, n)
	addPerCopy(c, n)
	if r.LeftOut > 0 {
		n[LeftOutName] = r.LeftOut
	}
	if r.Hidden > 0 {
		n["hidden_groups"] = float64(r.Hidden)
	}
	return n
}

// addGroupNumbers names a group's measures, with the hit and base counts behind its shares.
func addGroupNumbers(c *Checked, g Group, n Numbers) {
	for _, m := range c.Plan.Measures {
		for _, prefix := range []string{"", HitsPrefix, BasePrefix} {
			if v, ok := g.Values[prefix+m.Name]; ok {
				n[prefix+numberName(m.Name, g.Keys)] = v
			}
		}
	}
}

// addPerCopy names what one copy holds for each count or sum of an answer with no groups, on data that repeats one
// window: hdfs_1b holds 9 copies, so its 32,651,370 WARN lines are 3,627,930 in one copy.
func addPerCopy(c *Checked, n Numbers) {
	copies := float64(c.Table.Copies)
	if copies < 2 || len(c.Plan.Groups) > 0 {
		return
	}
	for _, m := range c.Plan.Measures {
		if v, ok := n[m.Name]; ok && c.sumsRows(m) {
			n[PerCopyPrefix+m.Name] = math.Round(v / copies)
		}
	}
}

// sumsRows says whether a measure adds rows up, so that a repeated window multiplies it: a count or a sum.
func (c *Checked) sumsRows(m Measure) bool {
	kind, _ := measureKind(m.Measure)
	return c.countLike(m) || kind == "sum"
}

func (c *Checked) countsRows() bool {
	return slices.ContainsFunc(c.Plan.Measures, c.sumsRows)
}

// addShares names each group's share of the total for a count measure, computed from the total's own SQL.
func addShares(c *Checked, r *Result, n Numbers) {
	if c.pinnedGroup() != "" {
		return
	}
	for _, m := range c.Plan.Measures {
		total, ok := r.Total.Values[m.Name]
		if !ok || total <= 0 || !c.countLike(m) {
			continue
		}
		for _, g := range r.Groups {
			if v, ok := g.Values[m.Name]; ok {
				n["share_"+numberName(m.Name, g.Keys)] = v / total
			}
		}
	}
}

// pinnedGroup is a group the plan's own filter holds to one value, whose share of the total is always one.
func (c *Checked) pinnedGroup() string {
	for _, g := range c.Plan.Groups {
		for _, f := range c.Plan.Filters {
			if f.Column == g && f.Op == "=" {
				return g
			}
		}
	}
	return ""
}

// addKeyNumbers names the group values that are numbers, such as year 2016 or hour 18, so the model's words can
// name them by placeholder.
func addKeyNumbers(c *Checked, g Group, n Numbers) {
	for i, k := range g.Keys {
		if v, err := strconv.ParseFloat(k, 64); err == nil && i < len(c.Plan.Groups) {
			n[slug(c.Plan.Groups[i])+"_"+slug(k)] = v
		}
	}
}

func numberName(measure string, keys []string) string {
	parts := []string{measure}
	for _, k := range keys {
		parts = append(parts, slug(k))
	}
	return strings.Join(parts, "_")
}

func slug(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			b.WriteRune(r)
		case b.Len() > 0 && !strings.HasSuffix(b.String(), "_"):
			b.WriteByte('_')
		}
	}
	out := strings.TrimSuffix(b.String(), "_")
	if out == "" {
		return "blank"
	}
	return out
}

func addLiterals(c *Checked, n Numbers) {
	for _, f := range c.Plan.Filters {
		if c.codeFilter(f) {
			continue
		}
		if period, ok := periodOf(f); ok {
			x, _ := strconv.ParseFloat(strings.ReplaceAll(period, "-", ""), 64)
			n[slug(f.Column)+"_"+slug(period)] = x
			continue
		}
		vals, ok := f.Value.([]any)
		if !ok {
			vals = []any{f.Value}
		}
		for _, v := range vals {
			if x, ok := literalNumber(v); ok {
				n[slug(f.Column)+"_"+slug(valueText(v))] = x
			} else if m, ok := v.(string); ok && monthValue.MatchString(m) {
				x, _ := strconv.ParseFloat(strings.ReplaceAll(m, "-", ""), 64)
				n[slug(f.Column)+"_"+slug(m)] = x
			}
		}
	}
}

// periodOf is the whole month or year a between filter on dates spans, such as 2011-11 for 2011-11-01 to 2011-11-30,
// so an answer can name it.
func periodOf(f Filter) (string, bool) {
	vals := filterAny(f)
	if f.Op != "between" || len(vals) != 2 {
		return "", false
	}
	from, err1 := parseDay(valueText(vals[0]))
	to, err2 := parseDay(valueText(vals[1]))
	if err1 != nil || err2 != nil || from.Day() != 1 || to.AddDate(0, 0, 1).Day() != 1 {
		return "", false
	}
	switch {
	case from.Year() == to.Year() && from.Month() == to.Month():
		return from.Format("2006-01"), true
	case from.Year() == to.Year() && from.Month() == time.January && to.Month() == time.December:
		return from.Format("2006"), true
	}
	return "", false
}

// parseDay reads a day written 2023-01-01, or as the day number 20230101 that GHCN dates are kept in.
func parseDay(v string) (time.Time, error) {
	if t, err := time.Parse("20060102", v); err == nil {
		return t, nil
	}
	return time.Parse("2006-01-02", v)
}

// codeFilter says whether a filter holds a column to a category code, such as payment type 1: the number names a
// kind of row, not an amount, so the words never get it to say "1 payments".
func (c *Checked) codeFilter(f Filter) bool {
	col, ok := c.Table.Column(f.Column)
	return ok && (f.Op == "=" || f.Op == "in") && !col.Time && col.Distinct > 0 && col.Distinct <= maxCodes
}

const maxCodes = 50

func literalNumber(v any) (float64, bool) {
	if f, ok := v.(float64); ok {
		return f, true
	}
	if s, ok := v.(string); ok && yearValue.MatchString(s) {
		f, err := strconv.ParseFloat(s, 64)
		return f, err == nil
	}
	return 0, false
}

func differing(a, b []string) int {
	n := 0
	for i := range min(len(a), len(b)) {
		if a[i] != b[i] {
			n++
		}
	}
	return n
}

// addChanges names the difference and the percent change from the first to the last group, for an answer that
// groups by one column and shows two groups.
func addChanges(c *Checked, r *Result, n Numbers) {
	if len(r.Groups) != 2 || differing(r.Groups[0].Keys, r.Groups[1].Keys) != 1 {
		return
	}
	first, last := r.Groups[0], r.Groups[1]
	for i := range first.Keys {
		if first.Keys[i] != last.Keys[i] {
			c.changeFrom, c.changeTo = first.Keys[i], last.Keys[i]
		}
	}
	for _, m := range c.Plan.Measures {
		a, okA := first.Values[m.Name]
		b, okB := last.Values[m.Name]
		if !okA || !okB {
			continue
		}
		n["diff_"+m.Name] = b - a
		if a != 0 {
			n["pct_"+m.Name] = (b - a) / math.Abs(a) * 100
		}
	}
}
