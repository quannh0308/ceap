package askceap

import (
	"slices"
	"strings"
)

// CheckLineTime refuses a plan that cuts the rows of a table which borrows its time from a link, such as order lines
// whose time is their order's purchase time, by the table's own time column, such as the shipping limit date, unless
// the question names that column.
func CheckLineTime(text string, s *Scope, c *Checked) error {
	base := s.linkedBase(c.Table.Dataset)
	if base == nil {
		return nil
	}
	linkTime := ""
	for _, l := range base.Links {
		for _, col := range l.Columns {
			if col.Time {
				linkTime = col.Name
			}
		}
	}
	if linkTime == "" {
		return nil
	}
	own := c.ownTimeCut(linkTime)
	if own == "" || namesTimeColumn(strings.ToLower(text), own) {
		return nil
	}
	return refuse("the time of a row of %s is %s, borrowed from its link; %s is another time the question does not name, so cut the rows with year:%s, month:%s or day:%s on the base table %s",
		c.Table.Dataset, linkTime, own, linkTime, linkTime, linkTime, base.Name)
}

// linkedBase is the base table of a dataset when it borrows columns from a link.
func (s *Scope) linkedBase(dataset string) *Table {
	for i := range s.Tables {
		if t := &s.Tables[i]; !t.Cube && t.Dataset == dataset && len(t.Links) > 0 {
			return t
		}
	}
	return nil
}

// ownTimeCut is the table's own time column a plan cuts its rows by: on a cube its time keys, on a base table a time
// column it does not borrow.
func (c *Checked) ownTimeCut(linkTime string) string {
	names := append(slices.Clone(c.Plan.Groups), filterColumns(c.Plan.Filters)...)
	for _, n := range names {
		if c.Table.Cube {
			if (n == GroupYear || n == "month" || n == "day" || n == "hour") && c.Table.Time != "" && c.Table.Time != linkTime {
				return c.Table.Time
			}
			continue
		}
		if _, column, ok := timeCut(n); ok {
			n = column
		}
		if col, ok := c.Table.Column(n); ok && col.Time && !c.Table.linked(n) {
			return n
		}
	}
	return ""
}

var plainTimeWords = []string{"date", "time", "timestamp", "datetime", "day", "at"}

func namesTimeColumn(low, column string) bool {
	for _, w := range strings.FieldsFunc(strings.ToLower(column), func(r rune) bool { return r == '_' || r == '.' }) {
		if len(w) >= minNamedValue && !slices.Contains(plainTimeWords, w) && strings.Contains(low, w[:minNamedValue]) {
			return true
		}
	}
	return false
}
