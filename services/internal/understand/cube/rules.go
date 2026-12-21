package cube

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

const (
	MaxRuleMonths      = 12
	MaxExamples        = 5
	MaxExampleScanRows = 10_000_000
	ExampleQueries     = 8
	MaxExampleColumns  = 8
)

// RuleCount is one clean rule with how many rows it names, their share, the months they fall in and five examples.
type RuleCount struct {
	Name         string              `json:"name"`
	Kind         string              `json:"kind"`
	SQL          string              `json:"sql"`
	Count        int64               `json:"count"`
	Share        float64             `json:"share"`
	Months       []string            `json:"months,omitempty"`
	Examples     []map[string]string `json:"examples,omitempty"`
	ExamplesNote string              `json:"examplesNote,omitempty"`
}

// timeline is the grain and month key a shape counts its rules by; no key when the shape has no calendar.
func timeline(p Plan) (grain string, keys []string) {
	switch {
	case p.Shape == ShapeTrip:
		return "month", []string{"month"}
	case p.Shape == ShapeTransaction && p.TimeKind == TimeCalendar:
		return "day", []string{"month"}
	case p.Shape == ShapeLog:
		return "hour_level", []string{"substr(day, 1, 7)"}
	case p.Shape == ShapeMeasure:
		return "month", []string{"month"}
	}
	return "base", nil
}

func countRules(ctx context.Context, q readout.QueryRunner, p Plan, st State) ([]RuleCount, error) {
	if len(p.Rules) == 0 {
		return []RuleCount{}, nil
	}
	grain, keys := timeline(p)
	values := make([]Value, 0, len(p.Rules))
	for i, r := range p.Rules {
		values = append(values, mapValue("rules", r.Name, fmt.Sprintf("r%d", i)))
	}
	cells, err := readGrain(ctx, q, p, grain, keys, values)
	if err != nil {
		return nil, err
	}
	out := make([]RuleCount, 0, len(p.Rules))
	for i, r := range p.Rules {
		rc := RuleCount{Name: r.Name, Kind: r.Kind, SQL: r.SQL(p.Derived())}
		type month struct {
			label string
			n     float64
		}
		var months []month
		for _, c := range cells.Rows {
			n := c.N[fmt.Sprintf("r%d", i)]
			rc.Count += int64(n)
			if n > 0 && len(c.Key) > 0 && c.Key[0] != "" {
				months = append(months, month{c.Key[0], n})
			}
		}
		slices.SortFunc(months, func(a, b month) int { return cmp.Or(cmp.Compare(b.n, a.n), strings.Compare(a.label, b.label)) })
		for _, m := range months[:min(len(months), MaxRuleMonths)] {
			rc.Months = append(rc.Months, m.label)
		}
		if st.Rows > 0 {
			rc.Share = float64(rc.Count) / float64(st.Rows)
		}
		out = append(out, rc)
	}
	return out, nil
}

// AddExamples reads five rows of each rule with rows, from the version's sample, else from a small table or from
// one month of a large one. Each row shows the columns the rule reads first, and only columns its readers may see.
func AddExamples(ctx context.Context, q readout.QueryRunner, p Plan, visible []string, rules []RuleCount) {
	if len(visible) == 0 {
		return
	}
	sem := make(chan struct{}, ExampleQueries)
	var wg sync.WaitGroup
	for i := range rules {
		if rules[i].Count == 0 {
			continue
		}
		names := exampleColumns(p, rules[i].Name, visible)
		cols := make([]string, 0, len(names))
		for _, v := range names {
			cols = append(cols, `"`+strings.ReplaceAll(v, `"`, `""`)+`"`)
		}
		wg.Add(1)
		go func(rc *RuleCount) {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			readExamples(ctx, q, p, cols, names, rc)
		}(&rules[i])
	}
	wg.Wait()
}

// exampleColumns are the visible columns a rule's example shows: the ones it reads and the times first.
func exampleColumns(p Plan, rule string, visible []string) []string {
	var first []string
	for _, r := range p.Rules {
		if r.Name == rule {
			first = append(first, r.Column, r.Unless)
		}
	}
	first = append(first, p.Time, p.End, p.Distance, p.Amount)
	var out []string
	for _, c := range append(first, visible...) {
		if c != "" && slices.Contains(visible, c) && !slices.Contains(out, c) && len(out) < MaxExampleColumns {
			out = append(out, c)
		}
	}
	return out
}

func readExamples(ctx context.Context, q readout.QueryRunner, p Plan, cols, names []string, rc *RuleCount) {
	pick := func(table, also string) [][]string {
		sqlText := fmt.Sprintf(`SELECT %s FROM %q WHERE _dataset_version = %d AND coalesce(%s, false)%s LIMIT %d`, strings.Join(cols, ", "), table, p.Version, rc.SQL, also, MaxExamples)
		rows, err := q.RunQuery(ctx, sqlText, nil)
		if err != nil {
			return nil
		}
		out := make([][]string, 0, len(rows))
		for _, r := range rows {
			out = append(out, r)
		}
		return out
	}
	rows := pick("ds_"+p.Dataset+"__sample", "")
	switch {
	case len(rows) > 0:
	case p.Rows <= MaxExampleScanRows:
		rows = pick("ds_"+p.Dataset, "")
	case len(rc.Months) > 0 && p.Time != "" && p.TimeKind != TimeIndex:
		rows = pick("ds_"+p.Dataset, monthFilter(p.Time, rc.Months[0]))
	}
	if len(rows) == 0 {
		rc.ExamplesNote = "No row of this rule is in the version's sample; the count comes from every row."
		return
	}
	for _, r := range rows {
		ex := map[string]string{}
		for j, name := range names {
			if j < len(r) {
				ex[name] = r[j]
			}
		}
		rc.Examples = append(rc.Examples, ex)
	}
}

// Keep is the WHERE predicate that keeps the plan's clean rows, for every query CEAP writes over the table.
func (p Plan) Keep() string { return clean.Keep(p.Rules, p.Derived()) }

// monthFilter keeps one month of the time column, so an example read scans one month of a large table.
func monthFilter(column, month string) string {
	q := `"` + strings.ReplaceAll(column, `"`, `""`) + `"`
	return fmt.Sprintf(" AND %s >= date_parse(%s, '%%Y-%%m') AND %s < date_add('month', 1, date_parse(%s, '%%Y-%%m'))", q, lit(month), q, lit(month))
}
