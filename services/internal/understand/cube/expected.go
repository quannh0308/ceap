package cube

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

const (
	// StartEmptyWhen is a column that is empty exactly where another column holds some values, as the source designs it.
	StartEmptyWhen = "empty_when"
	// MaxExpectedRows is the largest table CEAP scans to tell which values a column's blanks follow.
	MaxExpectedRows = 200_000_000
	// MaxDriverValues is the most values a column may hold to explain another column's blanks.
	MaxDriverValues = 30
	// MaxDrivers is how many such columns one scan reads.
	MaxDrivers = 4
	// PureShare is how close to all or none of a value's rows must be empty for the blanks to follow it.
	PureShare = 0.001
	// MostlyShare is the empty share at or over which a value still reads as a blank one, when another value is
	// wholly blank: cash withdrawals that name no partner account on all but a few rows.
	MostlyShare = 0.95
	// FilledShare is the empty share at or under which a value still reads as a filled one: chip payments with a few
	// merchant states missing. Its blanks stay a gap; only the rows of blank values are covered.
	FilledShare = 0.01
	// RareShare is the most of a table that values blank on only some rows may hold, when another value is wholly
	// blank: cancelled orders, some never approved and some never sent, beside orders that are never shipped.
	RareShare = 0.05
)

var numbered = regexp.MustCompile(`^(.*?)_?(\d+)$`)

// FindExpectedEmpty finds the columns of a table that are empty by design: blanks that follow the values of another
// column (bank is empty on every row that is not a transfer), or the later columns of a numbered series that a row
// fills only as far as it needs (param_3 to param_7 of a log template with two parameters). A scan reads the values
// of small tables; a numbered series reads the profile alone.
func FindExpectedEmpty(ctx context.Context, q readout.QueryRunner, t business.Table) ([]Start, error) {
	out := numberedSeries(t)
	done := map[string]bool{}
	for _, s := range out {
		done[s.Column] = true
	}
	empties, drivers := expectedCandidates(t, done)
	if q == nil || len(empties) == 0 || t.Rows > MaxExpectedRows {
		return out, nil
	}
	if len(drivers) > 0 {
		rows, err := q.RunQuery(ctx, expectedSQL(t, empties, drivers), nil)
		if err != nil {
			return out, fmt.Errorf("read which values the blanks of %s follow: %w", t.Dataset, err)
		}
		out = append(out, readExpected(t.Dataset, rows, empties, drivers)...)
	}
	return entityStarts(ctx, q, t, out, empties)
}

// MinEntityShare is the least share of a column's blanks that must sit on series that never record it, such as
// weather stations that never write an observation time for an element, for its blanks to follow the source.
const MinEntityShare = 0.5

// MaxSeriesKinds is the most values a column may hold to split each entity into series, as a station's elements.
const MaxSeriesKinds = 100

// entityStarts finds the columns some series never record at all: a station that writes no observation time for an
// element. Their blanks follow the source, and no owner can fill them. A column already explained is left out.
func entityStarts(ctx context.Context, q readout.QueryRunner, t business.Table, out []Start, empties []string) ([]Start, error) {
	left := slices.DeleteFunc(slices.Clone(empties), func(e string) bool {
		return slices.ContainsFunc(out, func(s Start) bool { return s.Column == e }) || slices.Contains(t.Key, e)
	})
	series := splitSeries(t, left)
	if len(left) == 0 || len(series) == 0 {
		return out, nil
	}
	rows, err := q.RunQuery(ctx, entitySQL(t, series, left), nil)
	if err != nil {
		return out, fmt.Errorf("read which %s series never record a column of %s: %w", words(strings.Join(series, " and ")), t.Dataset, err)
	}
	if len(rows) == 0 || len(rows[0]) < 1+4*len(left) {
		return out, nil
	}
	all, _ := strconv.ParseFloat(rows[0][0], 64)
	if all*2 > float64(t.Rows) {
		return out, nil
	}
	for i, col := range left {
		v := make([]float64, 4)
		for j := range v {
			v[j], _ = strconv.ParseFloat(rows[0][1+4*i+j], 64)
		}
		never, covered, blanks := v[0], v[2], v[3]
		if never == 0 || blanks == 0 || covered < MinEntityShare*blanks {
			continue
		}
		out = append(out, Start{Dataset: t.Dataset, Column: col, Kind: StartEmptyWhen, Value: strings.Join(series, ","), Rows: int64(blanks),
			Text: fmt.Sprintf("Never recorded on %s of %s %s series, and only on some rows of others: the source leaves it out, as expected.",
				count(never), count(all), words(strings.Join(series, " and ")))})
	}
	return out, nil
}

// splitSeries is how a table splits into series: each value of its own key, when the key repeats, with each value of its
// largest small text column; that column alone when key and kind together would leave a row or so per series, as
// days by element; else the key alone.
func splitSeries(t business.Table, empties []string) []string {
	var key dataset.ColumnProfile
	repeats := false
	if len(t.Key) == 1 {
		c, ok := t.Column(t.Key[0])
		key, repeats = c, ok && c.DistinctCount >= 2 && float64(c.DistinctCount)*2 <= float64(t.Rows)
	}
	kind, kinds := seriesKind(t, key.Name, empties)
	switch {
	case repeats && kind != "" && float64(key.DistinctCount*kinds)*2 <= float64(t.Rows):
		return []string{key.Name, kind}
	case kind != "":
		return []string{kind}
	case repeats:
		return []string{key.Name}
	}
	return nil
}

// seriesKind is the text column with the most values, at most MaxSeriesKinds, that splits a table into series.
func seriesKind(t business.Table, key string, empties []string) (name string, values int64) {
	most := int64(1)
	for i := range t.Columns {
		c := &t.Columns[i]
		if c.Type == "string" && c.Name != key && !slices.Contains(empties, c.Name) && !strings.HasPrefix(c.Name, "_") && c.DistinctCount > most && c.DistinctCount <= MaxSeriesKinds {
			name, most = c.Name, c.DistinctCount
		}
	}
	return name, most
}

// entitySQL counts, per column, the series that never and always record it, and the blanks on the series that never
// do, in one scan.
func entitySQL(t business.Table, series, empties []string) string {
	inner := []string{"count(*) AS n"}
	groups := make([]string, 0, len(series))
	for i, s := range series {
		inner = append(inner, fmt.Sprintf("%q AS k%d", s, i))
		groups = append(groups, strconv.Itoa(i+2))
	}
	outer := []string{"count(*)"}
	for i, e := range empties {
		inner = append(inner, fmt.Sprintf("count_if(%q IS NULL OR trim(CAST(%q AS varchar)) = '') AS e%d", e, e, i))
		outer = append(outer, fmt.Sprintf("count_if(e%d = n), count_if(e%d = 0), sum(if(e%d = n, e%d, 0)), sum(e%d)", i, i, i, i, i))
	}
	return fmt.Sprintf("SELECT %s FROM (SELECT %s FROM %q WHERE _dataset_version = %d GROUP BY %s)",
		strings.Join(outer, ", "), strings.Join(inner, ", "), "ds_"+t.Dataset, t.Version, strings.Join(groups, ", "))
}

func expectedCandidates(t business.Table, done map[string]bool) (empties, drivers []string) {
	for i := range t.Columns {
		c := &t.Columns[i]
		share := float64(c.Blanks()) / float64(max(t.Rows, 1))
		switch {
		case strings.HasPrefix(c.Name, "_") || done[c.Name]:
		case c.Blanks() > 0 && share >= PureShare && share < 1-PureShare:
			empties = append(empties, c.Name)
		}
		if c.DistinctCount >= 2 && c.DistinctCount <= MaxDriverValues && !strings.HasPrefix(c.Name, "_") && len(drivers) < MaxDrivers {
			drivers = append(drivers, c.Name)
		}
	}
	return empties, drivers
}

// expectedSQL counts rows and blanks of each empty column per value of each driver column, in one scan.
func expectedSQL(t business.Table, empties, drivers []string) string {
	inner := make([]string, 0, len(drivers)+len(empties))
	keys := make([]string, 0, len(drivers))
	sets := make([]string, 0, len(drivers))
	for i, d := range drivers {
		inner = append(inner, fmt.Sprintf("CAST(%q AS varchar) AS d%d", d, i))
		keys = append(keys, fmt.Sprintf("d%d", i))
		sets = append(sets, fmt.Sprintf("(d%d)", i))
	}
	outer := append(slices.Clone(keys), "count(*)")
	for i, e := range empties {
		inner = append(inner, fmt.Sprintf("(%q IS NULL OR trim(CAST(%q AS varchar)) = '') AS e%d", e, e, i))
		outer = append(outer, fmt.Sprintf("count_if(e%d)", i))
	}
	outer = append(outer, "grouping("+strings.Join(keys, ", ")+")")
	return fmt.Sprintf("SELECT %s FROM (SELECT %s FROM %q WHERE _dataset_version = %d) GROUP BY GROUPING SETS (%s)",
		strings.Join(outer, ", "), strings.Join(inner, ", "), "ds_"+t.Dataset, t.Version, strings.Join(sets, ", "))
}

type valueCount struct {
	value       string
	rows, empty float64
}

// readExpected reads the scan: a column follows a driver when every value is all empty or none empty.
func readExpected(table string, rows []readout.Row, empties, drivers []string) []Start {
	by := map[[2]int][]valueCount{}
	for _, r := range rows {
		if len(r) < len(drivers)+len(empties)+2 {
			continue
		}
		mask, _ := strconv.Atoi(r[len(r)-1])
		d := len(drivers) - 1 - bitOf(len(drivers), mask)
		if d < 0 {
			continue
		}
		n, _ := strconv.ParseFloat(r[len(drivers)], 64)
		for e := range empties {
			k, _ := strconv.ParseFloat(r[len(drivers)+1+e], 64)
			by[[2]int{e, d}] = append(by[[2]int{e, d}], valueCount{value: r[d], rows: n, empty: k})
		}
	}
	var out []Start
	for e, col := range empties {
		for d, driver := range drivers {
			if s, ok := followStart(table, col, driver, by[[2]int{e, d}]); ok && driver != col {
				out = append(out, s)
				break
			}
		}
	}
	return out
}

// bitOf is the driver a grouping-set row is for: the one bit of the grouping mask that is clear.
func bitOf(n, mask int) int {
	for i := range n {
		if mask&(1<<i) == 0 {
			return i
		}
	}
	return -1
}

func followStart(table, col, driver string, values []valueCount) (Start, bool) {
	var blank, filled []string
	var covered, total, rows, partial float64
	pure, mostly := 0, false
	for _, v := range values {
		total += v.empty
		rows += v.rows
		switch share := v.empty / max(v.rows, 1); {
		case share >= 1-PureShare:
			blank, covered, pure = append(blank, valueName(v.value)), covered+v.empty, pure+1
		case share >= MostlyShare:
			blank, covered, mostly = append(blank, valueName(v.value)), covered+v.empty, true
		case share <= FilledShare:
			filled = append(filled, valueName(v.value))
		default:
			blank, covered, mostly, partial = append(blank, valueName(v.value)), covered+v.empty, true, partial+v.rows
		}
	}
	if pure == 0 || len(filled) == 0 || total == 0 || partial > RareShare*rows {
		return Start{}, false
	}
	slices.Sort(blank)
	slices.Sort(filled)
	text := fmt.Sprintf("Empty when %s is %s, as expected.", words(driver), orList(blank))
	if mostly {
		text = fmt.Sprintf("Empty only where %s is %s, as expected.", words(driver), orList(blank))
	}
	if len(filled) < len(blank) && !mostly {
		text = fmt.Sprintf("Set only when %s is %s, and empty otherwise, as expected.", words(driver), orList(filled))
	}
	return Start{Dataset: table, Column: col, Kind: StartEmptyWhen, Value: driver, Rows: int64(covered), Text: text}, true
}

func valueName(v string) string { return cmp.Or(v, "not set") }

func orList(items []string) string {
	if len(items) == 1 {
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " or " + items[len(items)-1]
}

// numberedSeries finds the later columns of a series such as param_1 to param_8 whose blanks only grow along the
// series: a row fills the series only as far as it needs.
func numberedSeries(t business.Table) []Start {
	groups := map[string][]dataset.ColumnProfile{}
	for i := range t.Columns {
		if m := numbered.FindStringSubmatch(t.Columns[i].Name); len(m) == 3 && m[1] != "" {
			groups[m[1]] = append(groups[m[1]], t.Columns[i])
		}
	}
	var out []Start
	for _, prefix := range slices.Sorted(maps.Keys(groups)) {
		if cols := groups[prefix]; len(cols) >= 3 && growing(cols) {
			out = append(out, seriesStarts(t, prefix, cols)...)
		}
	}
	return out
}

func seriesStarts(t business.Table, prefix string, cols []dataset.ColumnProfile) []Start {
	var out []Start
	for i := range cols {
		c := &cols[i]
		if c.NullCount == 0 || c.NullCount >= t.Rows {
			continue
		}
		text := fmt.Sprintf("Empty when a row has fewer than %d %s values, as expected.", seriesIndex(c.Name), words(prefix))
		if seriesIndex(c.Name) <= 1 {
			text = fmt.Sprintf("Empty when a row has no %s values, as expected.", words(prefix))
		}
		out = append(out, Start{Dataset: t.Dataset, Column: c.Name, Kind: StartEmptyWhen, Value: prefix, Rows: c.NullCount, Text: text})
	}
	return out
}

func growing(cols []dataset.ColumnProfile) bool {
	slices.SortFunc(cols, func(a, b dataset.ColumnProfile) int { return cmp.Compare(seriesIndex(a.Name), seriesIndex(b.Name)) })
	for i := 1; i < len(cols); i++ {
		if cols[i].NullCount < cols[i-1].NullCount {
			return false
		}
	}
	return cols[len(cols)-1].NullCount > cols[0].NullCount
}

func seriesIndex(name string) int {
	m := numbered.FindStringSubmatch(name)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[2])
	return n
}
