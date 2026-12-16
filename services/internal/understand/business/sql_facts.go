package business

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	MaxMinority  = 0.15
	MinRepeatPct = 0.005
	MaxRepeatPct = 0.5
)

var datePrefix = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}`)

type Probe struct {
	SQL   string
	Facts func(rows [][]string) []Fact
}

func Quote(col string) string { return `"` + strings.ReplaceAll(col, `"`, `""`) + `"` }

func Pin(t Table) string {
	return fmt.Sprintf(`(SELECT * FROM "ds_%s" WHERE _dataset_version = %d)`, t.Dataset, t.Version)
}

func IsTime(c dataset.ColumnProfile) bool {
	if strings.HasPrefix(c.Type, "timestamp") || c.Type == "date" {
		return true
	}
	return c.Type == "string" && c.Min != nil && datePrefix.MatchString(*c.Min)
}

var smallNumber = regexp.MustCompile(`^\d{1,2}$`)

func IsScore(c dataset.ColumnProfile) bool {
	if c.DistinctCount < 2 || c.DistinctCount > 10 || strings.HasSuffix(c.Name, "_id") {
		return false
	}
	return c.Mean != nil || (c.Min != nil && c.Max != nil && smallNumber.MatchString(*c.Min) && smallNumber.MatchString(*c.Max))
}

func timeColumns(t Table, alias string) []string {
	var out []string
	for ic := range t.Columns {
		c := &t.Columns[ic]
		if IsTime(*c) && !c.Masked {
			out = append(out, alias+"."+Quote(c.Name))
		}
	}
	return out
}

func ts(col string) string { return "try_cast(" + col + " AS timestamp)" }

func source(g Group, l Link) string {
	return fmt.Sprintf(`%s a JOIN %s b ON b.%s = a.%s`, Pin(g.Table(l.From)), Pin(g.Table(l.To)), Quote(l.Column), Quote(l.Column))
}

func pairs(cols []string) [][2]string {
	var out [][2]string
	for i := range cols {
		for j := i + 1; j < len(cols); j++ {
			out = append(out, [2]string{cols[i], cols[j]})
		}
	}
	return out
}

func OrderProbes(g Group) []Probe {
	var out []Probe
	for _, t := range g.Tables {
		if p, ok := orderProbe(t.Dataset, Pin(t)+" a", pairs(timeColumns(t, "a"))); ok {
			out = append(out, p)
		}
	}
	for _, l := range g.Links {
		var cross [][2]string
		for _, x := range timeColumns(g.Table(l.From), "a") {
			for _, y := range timeColumns(g.Table(l.To), "b") {
				cross = append(cross, [2]string{x, y})
			}
		}
		if p, ok := orderProbe(l.From+" with "+l.To, source(g, l), cross); ok {
			out = append(out, p)
		}
	}
	return out
}

func orderProbe(scope, from string, ps [][2]string) (Probe, bool) {
	if len(ps) == 0 {
		return Probe{}, false
	}
	var sel []string
	for _, p := range ps {
		a, b := ts(p[0]), ts(p[1])
		sel = append(sel, fmt.Sprintf("count_if(%s IS NOT NULL AND %s IS NOT NULL)", a, b),
			fmt.Sprintf("count_if(%s < %s - INTERVAL '1' DAY)", a, b), fmt.Sprintf("count_if(%s < %s - INTERVAL '1' DAY)", b, a))
	}
	sql := "SELECT " + strings.Join(sel, ", ") + " FROM " + from
	return Probe{SQL: sql, Facts: func(rows [][]string) []Fact { return orderFacts(scope, sql, ps, rows) }}, true
}

func orderFacts(scope, sql string, ps [][2]string, rows [][]string) []Fact {
	if len(rows) != 1 {
		return nil
	}
	row := rows[0]
	var out []Fact
	for i, p := range ps {
		v, err := parseInts(row[3*i:min(len(row), 3*i+3)], 3)
		if err != nil || v[0] < MinSupport {
			continue
		}
		early, late, a, b := pickMinority(v[0], v[1], v[2], p[0], p[1])
		share := float64(early) / float64(v[0])
		if early < MinSupport || share > MaxMinority {
			continue
		}
		out = append(out, Fact{
			Kind: "contradiction", Dataset: scope, Columns: []string{bare(a), bare(b)},
			Question: fmt.Sprintf("Why is %s more than a day before %s in %s rows of %s?", words(bare(a)), words(bare(b)), count(early), scope),
			Finding:  fmt.Sprintf("In %s of %s rows (%s) %s is over a day before %s; the other way round it is %s rows.", count(early), count(v[0]), percent(share), words(bare(a)), words(bare(b)), count(late)),
			Score:    1 + float64(early)/1000, Support: early, SQL: sql, Action: "check",
		})
	}
	return out
}

func bare(col string) string {
	_, name, _ := strings.Cut(col, ".")
	return strings.Trim(name, `"`)
}

func pickMinority(n, ab, ba int64, a, b string) (early, late int64, first, second string) {
	if float64(ab) > float64(n)/2 {
		return ba, ab, b, a
	}
	if float64(ba) > float64(n)/2 || ab >= ba {
		return ab, ba, a, b
	}
	return ba, ab, b, a
}
