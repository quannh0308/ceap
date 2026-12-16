package business

import (
	"fmt"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const MinFacts = 3

func isRoleColumn(t Table, c dataset.ColumnProfile) bool {
	name := plain(c.Name)
	return !isKey(t, c.Name) && !c.Masked && len(c.TopValues) > 1 && (itemName.MatchString(name) || personName.MatchString(name))
}

func PatternFacts(g Group) []Fact {
	var out []Fact
	for _, t := range g.Tables {
		for ic := range t.Columns {
			c := &t.Columns[ic]
			if !isRoleColumn(t, *c) {
				continue
			}
			top := c.TopValues[0]
			out = append(out, Fact{
				Kind: "pattern", Dataset: t.Dataset, Columns: []string{c.Name},
				Question: fmt.Sprintf("Which %s values come up most in %s, and why?", words(c.Name), t.Dataset),
				Finding:  fmt.Sprintf("%q is the most frequent %s, in %s of %s rows.", clip(top.Value), words(c.Name), count(top.Count), count(c.RowCount)),
				Score:    0.5, Support: top.Count, Chart: topBars(*c), Action: "segment",
			})
		}
	}
	return out
}
