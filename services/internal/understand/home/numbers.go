package home

import (
	"cmp"
	"slices"
	"strconv"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

// TableNumbers are the counts of one table that every page reads.
type TableNumbers struct {
	Dataset, Noun, Role string
	Rows                int64
	Filled, Cells       int64
	From, To            string
}

// Numbers are the family's counts, built once per read: the total is the sum of the tables.
type Numbers struct {
	Rows     int64
	Tables   []TableNumbers
	Largest  string
	From, To string
	FromBy   string
	ToBy     string
	Trimmed  int64
}

func FamilyNumbers(f Family) Numbers {
	var n Numbers
	for i := range f.Members {
		m := &f.Members[i]
		t := TableNumbers{Dataset: m.Dataset, Noun: f.Noun(m.Dataset), Role: f.Kinds[m.Dataset], Rows: m.Rows}
		t.Filled, t.Cells = countFilled(f, *m)
		if from, to, outside, ok := columnSpan(*m); ok {
			t.From, t.To = from, to
			n.Trimmed += outside
		}
		n.Rows += m.Rows
		n.Tables = append(n.Tables, t)
		if t.From != "" && (n.From == "" || t.From < n.From) {
			n.From, n.FromBy = t.From, t.Dataset
		}
		if t.To != "" && t.To > n.To {
			n.To, n.ToBy = t.To, t.Dataset
		}
	}
	if len(n.Tables) > 0 {
		n.Largest = slices.MaxFunc(n.Tables, func(a, b TableNumbers) int { return cmp.Compare(a.Rows, b.Rows) }).Dataset
	}
	return n
}

func (n Numbers) Table(id string) TableNumbers {
	i := slices.IndexFunc(n.Tables, func(t TableNumbers) bool { return t.Dataset == id })
	if i < 0 {
		return TableNumbers{}
	}
	return n.Tables[i]
}

// Span is the family date range as months, such as "Jan 1993" to "Dec 1998", or as days when it is short.
func (n Numbers) Span() (from, to string, ok bool) {
	a, errA := time.Parse(time.DateOnly, n.From)
	b, errB := time.Parse(time.DateOnly, n.To)
	if errA != nil || errB != nil {
		return "", "", false
	}
	if b.Sub(a) < ShortSpanDays*24*time.Hour {
		return a.Format("2 Jan 2006"), b.Format("2 Jan 2006"), true
	}
	return a.Format("Jan 2006"), b.Format("Jan 2006"), true
}

// ShortSpanDays is the span under which the Summary dates the data by its days: a few days never read as a month.
const ShortSpanDays = 62

// EdgeShare is the share of rows cut at each end of a time column, the 0.1% and 99.9% points 43c uses.
const EdgeShare = 0.001

// columnSpan is the date range of a table's time column: the trimmed edges from its rows per day when the profile
// has them, with the rows dated outside, else its first and last value.
func columnSpan(m Member) (from, to string, outside int64, ok bool) {
	c, found := m.Column(m.Time)
	if !found || c.Min == nil || c.Max == nil {
		return "", "", 0, false
	}
	from, to = firstDate(*c.Min), firstDate(*c.Max)
	if c.Charts != nil && len(c.Charts.RowsPerDay) > 0 {
		from, to, outside = trimDays(c.Charts.RowsPerDay, m.Rows)
	}
	_, errA := time.Parse(time.DateOnly, from)
	_, errB := time.Parse(time.DateOnly, to)
	return from, to, outside, errA == nil && errB == nil
}

// StrayGapDays is the gap that sets a few dated rows apart from the rest, such as 2 taxi rides dated 2002 in a
// January 2024 file; StrayDayShare is how small an edge day is against the median day to count as stray on its own.
const (
	StrayGapDays  = 30
	StrayDayShare = 0.001
)

// DataSpan is the first and last day of a table's time column over its rows, with stray days at either edge left
// out: a few rows set apart by a month or more, or edge days with under 1 in 1,000 of a median day's rows, at most
// 0.1% of the rows in all. A real thin start, as the first card payments of 1991, stays.
func DataSpan(m Member) (from, to string, ok bool) {
	c, found := m.Column(m.Time)
	if !found || c.Min == nil || c.Max == nil {
		return "", "", false
	}
	from, to = firstDate(*c.Min), firstDate(*c.Max)
	if c.Charts != nil && len(c.Charts.RowsPerDay) > 0 {
		from, to = strayEdges(c.Charts.RowsPerDay)
	}
	_, errA := time.Parse(time.DateOnly, from)
	_, errB := time.Parse(time.DateOnly, to)
	return from, to, errA == nil && errB == nil
}

func strayEdges(days []dataset.DayCount) (from, to string) {
	from, to, _ = trimDays(days, 0)
	return from, to
}

// strayCut trims stray days from the edges of a table's rows per day, at most cut rows in all.
type strayCut struct {
	days         []dataset.DayCount
	small        float64
	cut, trimmed int64
}

// skip walks from an edge day toward stop and returns the first day that stays: tiny days go one by one, and a run
// of days set apart from the next by a gap goes whole while the rows cut stay under the limit.
func (c *strayCut) skip(i, stop, step int) int {
	for i != stop {
		if n := c.days[i].Count; float64(n) < c.small && c.trimmed+n <= c.cut {
			c.trimmed += n
			i += step
			continue
		}
		end, rows := c.cluster(i, stop, step)
		if end == stop || c.trimmed+rows > c.cut {
			return i
		}
		c.trimmed += rows
		i = end + step
	}
	return i
}

// cluster is the last day of the run that starts at i before a gap of StrayGapDays, and the rows it holds.
func (c *strayCut) cluster(i, stop, step int) (end int, rows int64) {
	for {
		rows += c.days[i].Count
		if i == stop || farApart(c.days[i].Day, c.days[i+step].Day) {
			return i, rows
		}
		i += step
	}
}

func farApart(a, b string) bool {
	x, errA := time.Parse(time.DateOnly, a)
	y, errB := time.Parse(time.DateOnly, b)
	d := y.Sub(x)
	return errA == nil && errB == nil && (d >= StrayGapDays*24*time.Hour || d <= -StrayGapDays*24*time.Hour)
}

// trimDays is the date range of a table from its rows per day by the stray-day rule DataSpan uses, with the rows it
// leaves out: "outside the range" always means stray dates set apart from the data, never its own thin edge days.
func trimDays(days []dataset.DayCount, rows int64) (from, to string, outside int64) {
	var total int64
	counts := make([]int64, len(days))
	for i, d := range days {
		total += d.Count
		counts[i] = d.Count
	}
	slices.Sort(counts)
	c := strayCut{days: days, small: StrayDayShare * float64(counts[len(counts)/2]), cut: int64(EdgeShare * float64(total))}
	lo := c.skip(0, len(days)-1, 1)
	first := c.trimmed
	c.trimmed = 0
	hi := c.skip(len(days)-1, lo, -1)
	if total > 0 {
		outside = (first + c.trimmed) * rows / total
	}
	return days[lo].Day, days[hi].Day, outside
}

func countFilled(f Family, m Member) (filled, cells int64) {
	for i := range m.Columns {
		c := &m.Columns[i]
		if m.Rows > 0 && !notCollected(*c) && !f.meansNone(&m, c) {
			blanks := c.Blanks()
			before := min(f.rowsBefore(m.Dataset, c.Name), blanks)
			filled, cells = filled+m.Rows-blanks, cells+m.Rows-before
		}
	}
	return filled, cells
}

// MaxCollectedShare is the filled share at or under which a column counts as not collected: at most 1 in 100,000 rows.
const MaxCollectedShare = 1e-5

func notCollected(c dataset.ColumnProfile) bool {
	return c.RowCount > 0 && float64(c.RowCount-c.Blanks()) <= MaxCollectedShare*float64(c.RowCount)
}

// Percent writes a share with one decimal: a share under 0.1% reads "under 0.1%" and a share under 1 never reads 100.0%.
func Percent(share float64) string {
	switch {
	case share <= 0:
		return "0%"
	case share < 0.001:
		return "under 0.1%"
	case share < 1 && share >= 0.9995:
		return "99.9%"
	}
	return strconv.FormatFloat(100*share, 'f', 1, 64) + "%"
}

// Absent is a column filled in at most 1 in 100,000 rows: not collected in this data, so not a gap.
type Absent struct {
	Dataset, Column string
	Filled, Rows    int64
	// Since is set for a column not collected before a date, with the rows dated before it.
	Since      string
	RowsBefore int64
}

func FindAbsent(f Family) []Absent {
	var out []Absent
	for i := range f.Members {
		m := &f.Members[i]
		for j := range m.Columns {
			if c := &m.Columns[j]; notCollected(*c) {
				out = append(out, Absent{Dataset: m.Dataset, Column: c.Name, Filled: c.RowCount - c.NullCount, Rows: c.RowCount})
			}
		}
	}
	for _, c := range f.Collected {
		out = append(out, Absent{Dataset: c.Dataset, Column: c.Column, Rows: f.Table(c.Dataset).Rows, Since: c.Since, RowsBefore: c.RowsBefore})
	}
	return out
}

// Explained is empty rows of a column that a field start or an empty pattern of the source explains.
// PerValue marks a start of one value of a small column; starts of different values cover different rows.
// Expected marks blanks the source leaves by design, such as a bank on rows that are not transfers: they need no
// data request, and the issue says so.
type Explained struct {
	Dataset, Column, Why string
	Rows                 int64
	PerValue             bool
	Expected             bool
}

// expectedEmpty is the explanation of a column's blanks the source leaves by design, when one covers them.
func (f Family) expectedEmpty(table string, c dataset.ColumnProfile, rows int64) (Explained, bool) {
	for _, e := range f.Explained {
		if e.Expected && e.Dataset == table && e.Column == c.Name && float64(c.Blanks()-e.Rows) <= MinRequestShare*float64(rows) {
			return e, true
		}
	}
	return Explained{}, false
}

// rowsBefore is how many empty rows of a column the source explains: dated before the column started to be
// collected, or covered by a field start the cube found. The larger count wins; they describe the same rows.
func (f Family) rowsBefore(table, column string) int64 {
	var before, values int64
	for _, c := range f.Collected {
		if c.Dataset == table && c.Column == column {
			before = c.RowsBefore
		}
	}
	for _, e := range f.Explained {
		switch {
		case e.Dataset != table || e.Column != column:
		case e.PerValue:
			values += e.Rows
		default:
			before = max(before, e.Rows)
		}
	}
	return max(before, values)
}
