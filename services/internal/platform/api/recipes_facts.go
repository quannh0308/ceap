package api

import (
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/finders"
	"github.com/quannh0308/ceap/services/internal/understand/findings"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

var unitColumns = []struct {
	re   *regexp.Regexp
	unit string
}{
	{regexp.MustCompile(`^(customer|client|buyer|user)_?(id|key|no)?$`), mr.UnitCustomer},
	{regexp.MustCompile(`^subscriber_?(id|key)?$`), mr.UnitSubscriber},
	{regexp.MustCompile(`^card_?(id|key|no|number)?$`), mr.UnitCard},
	{regexp.MustCompile(`^(account_?(id|key|no)?|nameorig)$`), mr.UnitAccount},
	{regexp.MustCompile(`^(order_?(id|key|no)?|invoice_?(id|no)?)$`), mr.UnitOrder},
}

func factsOf(f home.Family) mr.Facts {
	facts := mr.Facts{Units: map[string][]string{}, Columns: map[string][]string{}, Finders: slices.Collect(maps.Keys(findings.Titles))}
	for i := range f.Members {
		t := f.Members[i].Table
		facts.Columns[t.Dataset] = tableUnits(facts.Units, t)
		addRowUnit(facts.Units, t, f.Noun(t.Dataset))
		facts.Words, facts.Values = append(facts.Words, tableWords(f, t)...), append(facts.Values, tableValues(t)...)
		facts.Words = append(facts.Words, codeLabels(f, t)...)
		if p, ok := cube.BuildPlan(t); ok && p.Shape == cube.ShapeTrip {
			facts.Units[mr.UnitZoneHour] = []string{"place", "day", "hour"}
		}
	}
	for _, c := range []struct{ col, unit string }{{f.Shop.Buyer, mr.UnitCustomer}, {f.Shop.OrderKey, mr.UnitOrder}} {
		if _, ok := facts.Units[c.unit]; c.col != "" && !ok {
			facts.Units[c.unit] = []string{c.col}
		}
	}
	for i := range f.Labels {
		for _, leak := range f.Labels[i].Leakage {
			facts.Leakage = append(facts.Leakage, leak.Column)
		}
	}
	return facts
}

// personalProfiles are the family's tables whose entity profiles live in the personal store, by the finders' own rule.
func personalProfiles(f home.Family) map[string]bool {
	out := map[string]bool{}
	for i := range f.Members {
		t := f.Members[i].Table
		if plan := finders.PlanOf(t); plan.Shape != "" && finders.PersonalProfiles(plan.Shape) {
			out[t.Dataset] = true
		}
	}
	return out
}

func tableUnits(units map[string][]string, t business.Table) []string {
	names := make([]string, 0, len(t.Columns))
	for i := range t.Columns {
		name := t.Columns[i].Name
		if strings.HasSuffix(name, dataset.HashSuffix) {
			continue
		}
		names = append(names, name)
		addUnit(units, name)
	}
	return names
}

// addRowUnit gives the family a row unit, so a recipe on a table's own rows can be saved: the first column that names
// one row of its table, such as row_id or transaction_id, else the key CEAP read for the table.
func addRowUnit(units map[string][]string, t business.Table, noun string) {
	if _, ok := units[mr.UnitRow]; ok {
		return
	}
	for i := range t.Columns {
		if name := t.Columns[i].Name; check.NamesItsRow(name, t.Dataset, noun) {
			units[mr.UnitRow] = []string{name}
			return
		}
	}
	if len(t.Key) > 0 {
		units[mr.UnitRow] = t.Key
	}
}

func addUnit(units map[string][]string, column string) {
	plain := strings.ToLower(column)
	for _, u := range unitColumns {
		if _, ok := units[u.unit]; !ok && u.re.MatchString(plain) {
			units[u.unit] = []string{column}
		}
	}
}

// codeLabels are the words of the codes a table's columns hold: the code words CEAP knows for its columns and values,
// and the labels its packs give their code values.
func codeLabels(f home.Family, t business.Table) []string {
	var out []string
	for i := range t.Columns {
		c := &t.Columns[i]
		values := make([]string, 0, len(c.TopValues))
		for _, v := range c.TopValues {
			values = append(values, v.Value)
		}
		out = append(out, askceap.CodeLabels(c.Name, values)...)
		for k := range f.Group.Packs {
			for _, label := range f.Group.Packs[k].Words[packs.Plain(c.Name)] {
				out = append(out, label)
			}
		}
	}
	return out
}

// tableWords are a table's own words: its row noun, what it is about and what its columns mean.
func tableWords(f home.Family, t business.Table) []string {
	out := []string{f.Nouns[t.Dataset], f.Name}
	if t.Notes != nil {
		out = append(out, t.Notes.About, t.Notes.RowNoun)
		for _, m := range t.Notes.Meaning {
			out = append(out, m)
		}
	}
	return out
}

// tableValues are the values a table's columns hold most often, leaving out masked and personal columns.
func tableValues(t business.Table) []string {
	var personal []string
	if t.Notes != nil {
		personal = t.Notes.PII
		for c := range t.Notes.Personal {
			personal = append(personal, c)
		}
	}
	var out []string
	for i := range t.Columns {
		c := &t.Columns[i]
		if c.Masked || slices.Contains(personal, c.Name) {
			continue
		}
		for _, v := range c.TopValues {
			out = append(out, v.Value)
		}
	}
	return out
}
