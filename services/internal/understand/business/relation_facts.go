package business

import (
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

var ErrBadRow = errors.New("fact query returned an unexpected row")

const MinLagGap = 1.0

func parseInts(row []string, n int) ([]int64, error) {
	if len(row) < n {
		return nil, fmt.Errorf("%w: %d cells, want %d", ErrBadRow, len(row), n)
	}
	out := make([]int64, n)
	for i := range n {
		if row[i] == "" {
			continue
		}
		v, err := strconv.ParseInt(row[i], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("%w: %w", ErrBadRow, err)
		}
		out[i] = v
	}
	return out, nil
}

func isRepeatable(t Table, c dataset.ColumnProfile) bool {
	if isKey(t, c.Name) || c.Masked || c.DistinctCount < MinSupport {
		return false
	}
	ratio := float64(c.DistinctCount) / float64(max(1, c.NonNullCount))
	return strings.HasSuffix(c.Name, "_id") && ratio > 0.5 && ratio < 1
}

func RepeatProbes(g Group) []Probe {
	var out []Probe
	for _, t := range g.Tables {
		for ic := range t.Columns {
			c := &t.Columns[ic]
			if isRepeatable(t, *c) {
				out = append(out, repeatProbe(t, c.Name))
			}
			if isHeavy(t, *c) {
				out = append(out, paretoProbe(t, c.Name))
			}
		}
	}
	return out
}

func repeatProbe(t Table, col string) Probe {
	sql := fmt.Sprintf(`SELECT count(*), count_if(n >= 2), max(n) FROM (SELECT %s k, count(*) n FROM %s a WHERE %s IS NOT NULL GROUP BY 1)`, Quote(col), Pin(t), Quote(col))
	return Probe{SQL: sql, Facts: func(rows [][]string) []Fact {
		if len(rows) != 1 {
			return nil
		}
		v, err := parseInts(rows[0], 3)
		if err != nil || v[0] == 0 {
			return nil
		}
		share := float64(v[1]) / float64(v[0])
		if v[1] < MinSupport/10 || share < MinRepeatPct || share > MaxRepeatPct {
			return nil
		}
		return []Fact{{
			Kind: "repeat", Dataset: t.Dataset, Columns: []string{col},
			Question: fmt.Sprintf("Who are the %s %s values that appear in more than one %s row, up to %s times?", count(v[1]), words(col), t.Dataset, count(v[2])),
			Finding:  fmt.Sprintf("%s of %s %s values (%s) repeat in %s; the most repeated has %s rows.", count(v[1]), count(v[0]), words(col), percent(share), t.Dataset, count(v[2])),
			Score:    1 + math.Log10(float64(v[1])), Support: v[1], SQL: sql, Action: "segment",
		}}
	}}
}

func LagProbes(g Group) []Probe {
	var out []Probe
	for _, l := range g.Links {
		from, to := g.Table(l.From), g.Table(l.To)
		times := pairs(append(timeColumns(to, "b"), timeColumns(from, "a")...))
		if len(times) == 0 {
			continue
		}
		for is := range from.Columns {
			s := &from.Columns[is]
			if IsScore(*s) {
				out = append(out, lagProbe(g, l, s.Name, times))
			}
		}
	}
	return out
}

func lagProbe(g Group, l Link, score string, ps [][2]string) Probe {
	sel := []string{"CAST(a." + Quote(score) + " AS varchar)", "count(*)"}
	for _, p := range ps {
		sel = append(sel, fmt.Sprintf("round(avg(date_diff('hour', %s, %s) / 24.0), 1)", ts(p[0]), ts(p[1])))
	}
	sql := fmt.Sprintf(`SELECT %s FROM %s WHERE a.%s IS NOT NULL GROUP BY 1 HAVING count(*) >= %d ORDER BY 1`,
		strings.Join(sel, ", "), source(g, l), Quote(score), MinSupport)
	scope := l.From + " with " + l.To
	return Probe{SQL: sql, Facts: func(rows [][]string) []Fact { return bestLags(scope, score, ps, sql, rows) }}
}

func bestLags(scope, score string, ps [][2]string, sql string, rows [][]string) []Fact {
	var best []Fact
	for i, p := range ps {
		var col [][]string
		for _, r := range rows {
			if len(r) > i+2 {
				col = append(col, []string{r[0], r[1], r[i+2]})
			}
		}
		best = append(best, lagFacts(scope, score, p, sql, col)...)
	}
	sortFacts(best, nil)
	return best[:min(2, len(best))]
}

func lagFacts(scope, score string, p [2]string, sql string, rows [][]string) []Fact {
	var bars []Bar
	lo, hi := Bar{Value: math.Inf(1)}, Bar{Value: math.Inf(-1)}
	for _, r := range rows {
		v, err := strconv.ParseFloat(r[2], 64)
		if err != nil {
			continue
		}
		b := Bar{Label: r[0], Value: v}
		bars = append(bars, b)
		lo, hi = minBar(lo, b), maxBar(hi, b)
	}
	if len(bars) < 2 || hi.Value-lo.Value < MinLagGap {
		return nil
	}
	return []Fact{{
		Kind: "relation", Dataset: scope, Columns: []string{score, bare(p[0]), bare(p[1])},
		Question: fmt.Sprintf("Why do rows with %s %s take %.1f days from %s to %s, against %.1f days for %s %s?", words(score), hi.Label, hi.Value, words(bare(p[0])), words(bare(p[1])), lo.Value, words(score), lo.Label),
		Finding:  fmt.Sprintf("The days from %s to %s change with %s: %.1f at %s and %.1f at %s.", words(bare(p[0])), words(bare(p[1])), words(score), hi.Value, hi.Label, lo.Value, lo.Label),
		Score:    1 + (hi.Value-lo.Value)/2, Support: int64(len(rows)) * MinSupport, SQL: sql, Chart: bars, Action: "explain",
	}}
}

func minBar(a, b Bar) Bar {
	if b.Value < a.Value {
		return b
	}
	return a
}

func maxBar(a, b Bar) Bar {
	if b.Value > a.Value {
		return b
	}
	return a
}

const MinParetoShare = 0.1

func isHeavy(t Table, c dataset.ColumnProfile) bool {
	if isKey(t, c.Name) || c.Masked || c.DistinctCount < MinSupport || !strings.HasSuffix(c.Name, "_id") {
		return false
	}
	return float64(c.DistinctCount) <= 0.5*float64(c.NonNullCount)
}

func paretoProbe(t Table, col string) Probe {
	sql := fmt.Sprintf(`SELECT count(*), sum(n), sum(CASE WHEN r <= greatest(1, count(*) OVER () / 100) THEN n ELSE 0 END), max_by(k, n) FROM (SELECT k, n, row_number() OVER (ORDER BY n DESC) r FROM (SELECT CAST(%s AS varchar) k, count(*) n FROM %s a WHERE %s IS NOT NULL GROUP BY 1))`,
		Quote(col), Pin(t), Quote(col))
	sql = strings.Replace(sql, "SELECT count(*), sum(n), sum(CASE", "SELECT max(c), sum(n), sum(CASE", 1)
	sql = strings.Replace(sql, "count(*) OVER () / 100", "c / 100", 1)
	sql = strings.Replace(sql, "row_number() OVER (ORDER BY n DESC) r", "row_number() OVER (ORDER BY n DESC) r, count(*) OVER () c", 1)
	return Probe{SQL: sql, Facts: func(rows [][]string) []Fact { return paretoFacts(t, col, sql, rows) }}
}

func paretoFacts(t Table, col, sql string, rows [][]string) []Fact {
	if len(rows) != 1 || len(rows[0]) < 4 {
		return nil
	}
	v, err := parseInts(rows[0], 3)
	if err != nil || v[1] == 0 {
		return nil
	}
	share := float64(v[2]) / float64(v[1])
	if share < MinParetoShare {
		return nil
	}
	top := max(1, v[0]/100)
	return []Fact{{
		Kind: "skew", Dataset: t.Dataset, Columns: []string{col},
		Question: fmt.Sprintf("What makes the top %s of %s %s values hold %s of %s rows?", count(top), count(v[0]), words(col), percent(share), t.Dataset),
		Finding:  fmt.Sprintf("The top 1%% of %s values (%s of %s) hold %s of %s rows in %s; the largest is %s.", words(col), count(top), count(v[0]), percent(share), count(v[1]), t.Dataset, rows[0][3]),
		Score:    share * 10, Support: v[2], SQL: sql, Action: "segment",
	}}
}

const (
	MaxRateProbes = 6
	MinRateRatio  = 2.0
	MinRateHits   = 10
)

// NotCollected is a column filled in at most 1 in 100,000 rows: the source does not collect it, so it is not mined.
func NotCollected(c dataset.ColumnProfile) bool {
	return c.RowCount > 0 && float64(c.RowCount-c.NullCount) <= 1e-5*float64(c.RowCount)
}

func isCategory(t Table, c dataset.ColumnProfile) bool {
	return c.DistinctCount >= 2 && c.DistinctCount <= 30 && !isKey(t, c.Name) && !c.Masked && !IsScore(c) && !strings.HasSuffix(c.Name, "_id")
}

func RateProbes(g Group) []Probe {
	var out []Probe
	for _, t := range g.Tables {
		n := 0
		for is := range t.Columns {
			s := &t.Columns[is]
			for ic := range t.Columns {
				c := &t.Columns[ic]
				if IsScore(*s) && !NotCollected(*s) && isCategory(t, *c) && n < MaxRateProbes {
					out, n = append(out, rateProbe(t, s.Name, c.Name)), n+1
				}
			}
		}
	}
	return out
}

func rateProbe(t Table, score, cat string) Probe {
	sql := fmt.Sprintf(`SELECT CAST(%s AS varchar), count(*), avg(try_cast(%s AS double)), avg(avg(try_cast(%s AS double))) OVER () FROM %s a GROUP BY 1 HAVING count(*) >= %d ORDER BY 3 DESC`,
		Quote(cat), Quote(score), Quote(score), Pin(t), MinSupport)
	sql = strings.Replace(sql, "avg(avg(try_cast("+Quote(score)+" AS double))) OVER ()",
		"sum(sum(try_cast("+Quote(score)+" AS double))) OVER () / sum(count(try_cast("+Quote(score)+" AS double))) OVER ()", 1)
	return Probe{SQL: sql, Facts: func(rows [][]string) []Fact { return rateFacts(t, score, cat, sql, rows) }}
}

func rateFacts(t Table, score, cat, sql string, rows [][]string) []Fact {
	if len(rows) < 2 || len(rows[0]) < 4 {
		return nil
	}
	top, err1 := strconv.ParseFloat(rows[0][2], 64)
	all, err2 := strconv.ParseFloat(rows[0][3], 64)
	n, err3 := strconv.ParseFloat(rows[0][1], 64)
	hits := int64(math.Round(top * n))
	if err1 != nil || err2 != nil || err3 != nil || all <= 0 || top/all < MinRateRatio || hits < MinRateHits {
		return nil
	}
	var bars []Bar
	for _, r := range rows[:min(8, len(rows))] {
		v, _ := strconv.ParseFloat(r[2], 64)
		bars = append(bars, Bar{Label: r[0], Value: math.Round(v*10000) / 10000})
	}
	return []Fact{{
		Kind: "relation", Dataset: t.Dataset, Columns: []string{score, cat},
		Question: fmt.Sprintf("Why is %s %.1fx higher when %s is %q?", words(score), top/all, words(cat), rows[0][0]),
		Finding:  rateFinding(t, score, cat, rows[0][0], int64(n), top, all),
		Score:    top / all, Support: hits, SQL: sql, Chart: bars, Action: "program",
	}}
}

func rateFinding(t Table, score, cat, value string, n int64, top, all float64) string {
	if !isFlagColumn(t, score) {
		return fmt.Sprintf("Average %s is %.4f for %s %q (%s rows) against %.4f over all %s rows.", words(score), top, words(cat), value, count(n), all, t.Dataset)
	}
	inside, overall := comparedPercents(top, all)
	return fmt.Sprintf("%s is %.1f times as common for %s %q: %s of %s rows, against %s over all %s rows.",
		sentenceStart(flagWord(score)), top/all, words(cat), value, inside, count(n), overall, count(t.Rows))
}

func sentenceStart(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

func isFlagColumn(t Table, name string) bool {
	for i := range t.Columns {
		if c := &t.Columns[i]; c.Name == name {
			return c.DistinctCount == 2 && c.Min != nil && c.Max != nil && *c.Min == "0" && *c.Max == "1"
		}
	}
	return false
}

func flagWord(col string) string {
	w := words(col)
	if rest, ok := strings.CutPrefix(w, "is "); ok {
		return rest
	}
	return "flagged " + w
}
