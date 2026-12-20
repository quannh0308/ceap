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

// Span is the family date range as months, such as "Jan 1993" to "Dec 1998".
func (n Numbers) Span() (from, to string, ok bool) {
	a, errA := time.Parse(time.DateOnly, n.From)
	b, errB := time.Parse(time.DateOnly, n.To)
	if errA != nil || errB != nil {
		return "", "", false
	}
	return a.Format("Jan 2006"), b.Format("Jan 2006"), true
}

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

func trimDays(days []dataset.DayCount, rows int64) (from, to string, outside int64) {
	var total int64
	for _, d := range days {
		total += d.Count
	}
	cut := int64(EdgeShare * float64(total))
	lo, hi, below, above := 0, len(days)-1, int64(0), int64(0)
	for lo < hi && below+days[lo].Count <= cut {
		below += days[lo].Count
		lo++
	}
	for hi > lo && above+days[hi].Count <= cut {
		above += days[hi].Count
		hi--
	}
	if total > 0 {
		outside = (below + above) * rows / total
	}
	return days[lo].Day, days[hi].Day, outside
}

func countFilled(f Family, m Member) (filled, cells int64) {
	for i := range m.Columns {
		c := &m.Columns[i]
		if f.hasRole(m.Dataset, c.Name) && m.Rows > 0 && !notCollected(*c) && !f.meansNone(&m, c) {
			before := min(f.rowsBefore(m.Dataset, c.Name), c.NullCount)
			filled, cells = filled+m.Rows-c.NullCount, cells+m.Rows-before
		}
	}
	return filled, cells
}

// MaxCollectedShare is the filled share at or under which a column counts as not collected: at most 1 in 100,000 rows.
const MaxCollectedShare = 1e-5

func notCollected(c dataset.ColumnProfile) bool {
	return c.RowCount > 0 && float64(c.RowCount-c.NullCount) <= MaxCollectedShare*float64(c.RowCount)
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
		if e.Expected && e.Dataset == table && e.Column == c.Name && float64(c.NullCount-e.Rows) <= MinRequestShare*float64(rows) {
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
