package finders

import (
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

var (
	numberType = regexp.MustCompile(`(?i)int|long|double|float|decimal|real|numeric`)
	notMeasure = regexp.MustCompile(`[^a-z0-9_]+`)
)

// FamilyProfile is the profile of the family's own customer table when the story reads another table, such as the
// subscribers of a telco family whose story is its network log. Its key is always personal.
type FamilyProfile struct {
	Dataset string      `json:"dataset"`
	Version int         `json:"version"`
	Rows    int64       `json:"rows"`
	Plan    ProfilePlan `json:"plan"`
}

// CustomerFamilyProfile plans the profile of the main table of a family whose story is another table: one row per
// customer key, the mean of its own numbers, a lookup of every number in each table its rows point at, and a count
// per week (or in total) of each table that points at it. ok is false when the main table has no single customer key.
func CustomerFamilyProfile(g business.Group, story string, labels []string) (*FamilyProfile, bool) {
	main := g.Table(g.Main)
	if g.Main == "" || g.Main == story || main.Dataset == "" || len(main.Key) != 1 || !entityNames[1].MatchString(main.Key[0]) {
		return nil, false
	}
	key := main.Key[0]
	pp := ProfilePlan{Kind: "customer", Key: key, Since: main.Time, Labels: slices.Clone(labels)}
	pp.Measures = numbers(main, append([]string{key}, labels...))
	for _, l := range g.Links {
		switch {
		case l.From == g.Main && l.To != g.Main:
			other := g.Table(l.To)
			for _, col := range numbers(other, append([]string{l.Column}, labels...)) {
				pp.Lookups = append(pp.Lookups, Lookup{Dataset: l.To, On: l.Column, Column: col, Measure: measureName(l.To, col)})
			}
		case l.To == g.Main && l.From != g.Main && l.Column == key:
			other := g.Table(l.From)
			j := Join{Dataset: l.From, Key: key, Measure: measureName(l.From, "count"), Per: "total"}
			if other.Time != "" {
				j.Measure, j.Per, j.Time = measureName(l.From, "per_week"), "week", other.Time
			}
			pp.Joins = append(pp.Joins, j)
		}
	}
	return &FamilyProfile{Dataset: main.Dataset, Version: main.Version, Rows: main.Rows, Plan: pp}, true
}

// numbers are the table's number columns a profile may average: not its keys, labels or CEAP's own columns.
func numbers(t business.Table, skip []string) []string {
	var out []string
	for i := range t.Columns {
		c := &t.Columns[i]
		if numberType.MatchString(c.Type) && !c.Masked && !strings.HasPrefix(c.Name, "_") && !slices.Contains(skip, c.Name) && !slices.Contains(t.Key, c.Name) {
			out = append(out, c.Name)
		}
	}
	return out
}

// measureName is the profile measure for a column of another table: the table's last word and the column, such as
// plans_monthly_fee for monthly_fee in telco_plans.
func measureName(dataset, col string) string {
	word := dataset[strings.LastIndex(dataset, "_")+1:]
	name := notMeasure.ReplaceAllString(strings.ToLower(word+"_"+col), "_")
	if name == "" || name[0] < 'a' || name[0] > 'z' {
		name = "m_" + name
	}
	return name[:min(len(name), 41)]
}
