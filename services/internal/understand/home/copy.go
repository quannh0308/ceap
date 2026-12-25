package home

import (
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

// MinSharedColumns is the share of a table's columns another table must hold for the first to read as its copy.
const MinSharedColumns = 0.9

// CopyOf is a larger table a table is a test copy of: the same columns, its dates inside the larger one's, fewer rows.
type CopyOf struct {
	Dataset string `json:"dataset"`
	Text    string `json:"text"`
}

// FindCopyOf says whether t is a test copy of other.
func FindCopyOf(t, other business.Table) (CopyOf, bool) {
	if other.Dataset == t.Dataset || other.Rows <= t.Rows || t.Time == "" || len(t.Columns) == 0 {
		return CopyOf{}, false
	}
	shared := 0
	for i := range t.Columns {
		if _, ok := other.Column(t.Columns[i].Name); ok {
			shared++
		}
	}
	if float64(shared) < MinSharedColumns*float64(len(t.Columns)) {
		return CopyOf{}, false
	}
	mine, _ := t.Column(t.Time)
	theirs, ok := other.Column(t.Time)
	from, to, okMine := daySpan(mine)
	oFrom, oTo, okTheirs := daySpan(theirs)
	if !ok || !okMine || !okTheirs || from < oFrom || to > oTo {
		return CopyOf{}, false
	}
	return CopyOf{Dataset: other.Dataset, Text: fmt.Sprintf("A test copy of %s: %d of its columns, %s to %s inside its %s to %s, %s of its %s rows.",
		other.Dataset, shared, monthOf(from), monthOf(to), monthOf(oFrom), monthOf(oTo), formatCount(t.Rows), formatCount(other.Rows))}, true
}

// FindExactCopy says whether t is an exact copy of other, an older table: the same rows and the same columns, each with
// the same count of values, smallest and largest value, whether or not the tables have a time column.
func FindExactCopy(t, other business.Table) (CopyOf, bool) {
	if other.Dataset == t.Dataset || other.Rows != t.Rows || len(t.Columns) == 0 || len(other.Columns) != len(t.Columns) {
		return CopyOf{}, false
	}
	for i := range t.Columns {
		c := t.Columns[i]
		o, ok := other.Column(c.Name)
		if !ok || o.DistinctCount != c.DistinctCount || deref(o.Min) != deref(c.Min) || deref(o.Max) != deref(c.Max) {
			return CopyOf{}, false
		}
	}
	return CopyOf{Dataset: other.Dataset, Text: fmt.Sprintf("A test copy of %s: the same %d columns and %s rows, loaded after it.",
		other.Dataset, len(t.Columns), formatCount(t.Rows))}, true
}

func deref(s *string) string {
	if s == nil {
		return ""
	}
	return *s
}

func daySpan(c dataset.ColumnProfile) (from, to string, ok bool) {
	if c.Min == nil || c.Max == nil || len(*c.Min) < 10 || len(*c.Max) < 10 {
		return "", "", false
	}
	return (*c.Min)[:10], (*c.Max)[:10], true
}

func monthOf(day string) string {
	months := []string{"Jan", "Feb", "Mar", "Apr", "May", "Jun", "Jul", "Aug", "Sep", "Oct", "Nov", "Dec"}
	parts := strings.Split(day, "-")
	if len(parts) < 2 {
		return day
	}
	var m int
	if _, err := fmt.Sscanf(parts[1], "%d", &m); err != nil || m < 1 || m > 12 {
		return day
	}
	return months[m-1] + " " + parts[0]
}
