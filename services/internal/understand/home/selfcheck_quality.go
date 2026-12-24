package home

import (
	"fmt"
	"strings"

	wording "github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

// WideEmptyShare is the share of empty rows at which any column is a quality issue, with or without a role: a column
// empty on more rows than this changes every count grouped by it.
const WideEmptyShare = 0.05

// UnlistedEmpty is CEAP's own check that the quality list names every column empty on more than WideEmptyShare of its
// rows: one line per such column with no issue, as a column that empty changes every count grouped by it.
func UnlistedEmpty(f Family, issues []Issue) []string {
	listed := map[string]bool{}
	for i := range issues {
		listed[issues[i].Dataset+":"+issues[i].Column] = true
	}
	var out []string
	for _, m := range f.Members {
		for i := range m.Columns {
			c := &m.Columns[i]
			empty := c.Blanks() - min(f.rowsBefore(m.Dataset, c.Name), c.Blanks())
			_, read := f.readingOf(&m, c)
			_, expected := f.expectedEmpty(m.Dataset, *c, m.Rows)
			if m.Rows == 0 || float64(empty) <= WideEmptyShare*float64(m.Rows) || notCollected(*c) || read || expected || listed[m.Dataset+":"+c.Name] {
				continue
			}
			out = append(out, fmt.Sprintf("%s is empty on %s of %s, and the quality list does not say so.", memberColumn(m, c.Name), Percent(float64(c.Blanks())/float64(m.Rows)), CountOf(m.Rows, f.Noun(m.Dataset))))
		}
	}
	return out
}

// SpanHits is CEAP's own check that the Summary's date range is the data's own: per table, the range the Summary gives
// must be the first and last day of its rows with only stray dates left out, so thin real edge days are never called
// dates outside the range.
func SpanHits(f Family) []string {
	var out []string
	for _, m := range f.Members {
		from, to, outside, ok := columnSpan(m)
		own, ownTo, found := DataSpan(m)
		if !ok || !found || (from == own && to == ownTo) {
			continue
		}
		out = append(out, fmt.Sprintf("The Summary gives %s from %s to %s and leaves out %s as dated outside it, but its rows run from %s to %s with no stray dates there.",
			Plural(f.Noun(m.Dataset)), from, to, formatCount(outside), own, ownTo))
	}
	return out
}

// KeyHits is CEAP's own check that a repeated-keys issue is only on a column that names one row of its table: a
// person, account or time column repeats by design.
func KeyHits(f Family, issues []Issue) []string {
	var out []string
	for i := range issues {
		is := &issues[i]
		if strings.HasPrefix(is.ID, "check:") && strings.Contains(is.ID, ":unique_key:") && is.Column != "" && !check.NamesItsRow(is.Column, is.Dataset, f.Noun(is.Dataset)) {
			out = append(out, fmt.Sprintf("%q flags repeats of %s, which does not name one %s, so it repeats by design.", is.Label, is.Column, f.Noun(is.Dataset)))
		}
	}
	return out
}

// memberColumn is a column's label as an owner reads it: its words, or its meaning label when its raw name split into
// fragments.
func memberColumn(m Member, col string) string {
	meaning := ""
	if m.Notes != nil {
		meaning = m.Notes.Meaning[col]
	}
	return wording.ColumnName(labelColumn(m.Role, col), meaning)
}
