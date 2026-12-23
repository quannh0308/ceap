package askceap

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var (
	dayValue   = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	monthValue = regexp.MustCompile(`^\d{4}-\d{2}$`)
	yearValue  = regexp.MustCompile(`^\d{4}$`)
	stampValue = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}(:\d{2})?$`)
	rangeOps   = []string{"<", "<=", ">", ">=", "between"}
	filterOps  = append([]string{"=", "!=", "in", OpContains}, rangeOps...)
)

// OpContains keeps the rows whose text column holds a word, such as the log templates that name DataNode.
const OpContains = "contains"

func (c *Checked) checkFilters() error {
	for i := range c.Plan.Filters {
		if err := c.checkFilter(&c.Plan.Filters[i]); err != nil {
			return err
		}
	}
	return nil
}

func (c *Checked) checkFilter(f *Filter) error {
	if !slices.Contains(filterOps, f.Op) {
		return refuse("filter op %q is not one of %s", f.Op, strings.Join(filterOps, " "))
	}
	col, err := c.filterColumn(f.Column)
	if err != nil {
		return err
	}
	compared, err := c.comparedColumn(col, f)
	if err != nil || compared {
		return err
	}
	if f.Op == OpContains {
		return checkContains(col, f.Value)
	}
	if col.Number() && col.Distinct > MaxValues && !slices.Contains(rangeOps, f.Op) && !c.Table.Cube {
		return refuse("%s holds %d values; filter it by a range", col.Name, col.Distinct)
	}
	f.Value, err = typeValue(col, f.Op, f.Value)
	return err
}

func checkContains(col Column, v any) error {
	w, ok := v.(string)
	switch {
	case col.Time || col.Number() || col.Bool():
		return refuse("contains reads a text column, and %s is not one", col.Name)
	case !ok || strings.TrimSpace(w) == "" || len(w) > MaxTextValue:
		return refuse("contains takes one text value of at most %d characters", MaxTextValue)
	}
	return nil
}

// comparedColumn reads a filter whose value names another column of the same base table, as in "delivered after the
// estimated date": both columns must be times, or both numbers, and the op a comparison.
// It rewrites the value as {"column":"<name>"} and says whether the filter compares two columns.
func (c *Checked) comparedColumn(col Column, f *Filter) (compared bool, err error) {
	name, ok := otherColumnOf(*f)
	if !ok {
		if name, ok = c.columnNamedAsValue(f); !ok {
			return false, nil
		}
	}
	other, err := c.baseColumn(name)
	switch {
	case err != nil:
		return false, err
	case c.Table.Cube:
		return false, refuse("a cube cannot compare two columns; compare %s with %s on the base table", f.Column, name)
	case !slices.Contains(rangeOps, f.Op) || f.Op == "between":
		return false, refuse("two columns compare with <, <=, > or >=, not %s", f.Op)
	case name == col.Name || col.Time != other.Time || !col.Time && (!col.Number() || !other.Number()):
		return false, refuse("%s and %s are not two times or two numbers, so they do not compare", col.Name, name)
	}
	f.Value = map[string]any{"column": name}
	return true, nil
}

// columnNamedAsValue is the column a base-table range filter names as its text value, as the model writes "delivered
// after the estimated date".
func (c *Checked) columnNamedAsValue(f *Filter) (string, bool) {
	s, isText := f.Value.(string)
	if !isText || c.Table.Cube || !slices.Contains(rangeOps, f.Op) || f.Op == "between" {
		return "", false
	}
	name := strings.TrimSpace(s)
	_, known := c.Table.Column(name)
	return name, known
}

// otherColumnOf is the column a filter compares its column with, when its value is {"column":"<name>"}.
func otherColumnOf(f Filter) (string, bool) {
	m, ok := f.Value.(map[string]any)
	if !ok {
		return "", false
	}
	name, ok := m["column"].(string)
	return name, ok && name != ""
}

func (c *Checked) filterColumn(name string) (Column, error) {
	if c.Table.Cube {
		return c.cubeColumn(name)
	}
	if cut, column, ok := timeCut(name); ok {
		col, err := c.baseColumn(column)
		if err == nil && !col.Time {
			err = refuse("%s of %s needs a time column", cut, column)
		}
		return Column{Name: name, Type: "string", Time: true}, err
	}
	return c.baseColumn(name)
}

// typeValue types a filter value by its column: numbers stay numbers, text matches a known value with case folded.
func typeValue(col Column, op string, v any) (any, error) {
	list, isList := v.([]any)
	switch {
	case op == "in" && (!isList || len(list) == 0 || len(list) > MaxLimit):
		return nil, refuse("in takes a list of 1 to %d values", MaxLimit)
	case op == "between" && (!isList || len(list) != 2):
		return nil, refuse("between takes two values")
	case op != "in" && op != "between" && isList:
		return nil, refuse("%s takes one value", op)
	}
	if !isList {
		return typeOne(col, v)
	}
	out := make([]any, 0, len(list))
	for _, x := range list {
		t, err := typeOne(col, x)
		if err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	if op == "in" {
		slices.SortFunc(out, func(a, b any) int { return cmp.Compare(fmt.Sprint(a), fmt.Sprint(b)) })
		out = slices.CompactFunc(out, func(a, b any) bool { return fmt.Sprint(a) == fmt.Sprint(b) })
	}
	return out, nil
}

func typeOne(col Column, v any) (any, error) {
	if col.Bool() {
		return typeBool(col, v)
	}
	if col.Number() || col.Name == "hour" {
		return typeNumber(col, v)
	}
	s := strings.TrimSpace(fmt.Sprint(v))
	if f, ok := v.(float64); ok {
		s = strconv.FormatFloat(f, 'f', -1, 64)
	}
	if len(s) > MaxTextValue {
		return nil, refuse("a text value is at most %d characters", MaxTextValue)
	}
	return matchText(col, s)
}

func typeBool(col Column, v any) (any, error) {
	switch strings.ToLower(strings.TrimSpace(fmt.Sprint(v))) {
	case "true", "yes", "1":
		return true, nil
	case "false", "no", "0":
		return false, nil
	}
	return nil, refuse("%s holds true or false, not %v", col.Name, v)
}

func typeNumber(col Column, v any) (any, error) {
	switch x := v.(type) {
	case float64:
		return x, nil
	case int:
		return float64(x), nil
	case string:
		if f, err := strconv.ParseFloat(strings.TrimSpace(x), 64); err == nil {
			return f, nil
		}
	}
	return nil, refuse("%s holds numbers, not %v", col.Name, v)
}

func matchText(col Column, s string) (any, error) {
	switch {
	case col.Name == GroupYear && yearValue.MatchString(s):
		return s, nil
	case col.Name == "day" && dayValue.MatchString(s), col.Name == "month" && monthValue.MatchString(s):
		return s, nil
	case col.Time && (dayValue.MatchString(s) || monthValue.MatchString(s) || yearValue.MatchString(s) || hourValue(s) || stampValue.MatchString(s)):
		return s, nil
	case col.Time:
		return nil, refuse("%s is a time; filter it on a year, a month or a day such as 2018 or 2018-03-01, or compare it with another time column as {\"column\":\"<name>\"}", col.Name)
	case len(col.Values) == 0 && col.Name != GroupYear && col.Name != "day" && col.Name != "month":
		return s, nil
	}
	for _, known := range col.Values {
		if strings.EqualFold(known, s) {
			return known, nil
		}
	}
	if known, ok := spelledValue(col.Values, s); ok {
		return known, nil
	}
	if known, ok := everydayValue(col.Values, s); ok {
		return known, nil
	}
	return nil, &Clarify{Column: col.Name, Asked: s, Nearest: nearest(col.Values, s, 3)}
}

func hourValue(s string) bool {
	n, err := strconv.Atoi(s)
	return err == nil && n >= 0 && n <= 23
}

// nearest are the known values closest to s by edit distance, case folded.
func nearest(values []string, s string, n int) []string {
	type scored struct {
		v string
		d int
	}
	all := make([]scored, 0, len(values))
	for _, v := range values {
		all = append(all, scored{v, distance(strings.ToLower(v), strings.ToLower(s))})
	}
	slices.SortStableFunc(all, func(a, b scored) int { return cmp.Compare(a.d, b.d) })
	out := []string{}
	for _, x := range all[:min(n, len(all))] {
		out = append(out, x.v)
	}
	return out
}

func distance(a, b string) int {
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		cur := make([]int, len(b)+1)
		cur[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return prev[len(b)]
}
