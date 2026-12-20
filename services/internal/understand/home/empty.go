package home

import "github.com/quannh0308/ceap/services/internal/ingest/dataset"

// EmptyByDesign is why each empty column of a table needs no data request: not collected in this data, empty by the
// source's design, confirmed to mean none, or empty only where a field start the data shows explains it.
func EmptyByDesign(f Family, table string) map[string]string {
	out := map[string]string{}
	m := f.member(table)
	for i := range m.Columns {
		c := &m.Columns[i]
		if c.NullCount == 0 || m.Rows == 0 {
			continue
		}
		if why, ok := f.emptyReason(m, c); ok {
			out[c.Name] = why
		}
	}
	return out
}

func (f Family) emptyReason(m Member, c *dataset.ColumnProfile) (string, bool) {
	switch {
	case notCollected(*c):
		return words(c.Name) + " is not collected in this data, so its blanks are no gap.", true
	case f.meansNone(&m, c):
		return "An empty " + words(c.Name) + " means none.", true
	}
	if e, ok := f.expectedEmpty(m.Dataset, *c, m.Rows); ok {
		return e.Why, true
	}
	empty := c.NullCount - min(f.rowsBefore(m.Dataset, c.Name), c.NullCount)
	if float64(empty) <= MinRequestShare*float64(m.Rows) && empty < c.NullCount {
		return words(c.Name) + " starts later or is not recorded by every source, so its blanks are no gap.", true
	}
	return "", false
}
