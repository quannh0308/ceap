package business

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const (
	MinSupport      = 100
	MinConcentrate  = 0.2
	MinOverEven     = 3.0
	MinRepeatedText = 5
	MinTextLength   = 20
	MinSpike        = 5.0
)

type Fact struct {
	Kind     string
	Dataset  string
	Columns  []string
	Question string
	Finding  string
	Score    float64
	Support  int64
	SQL      string
	Action   string
	Chart    []Bar
	Next     Next
	Worded   string
	Drill    *Drill
}

type Bar struct {
	Label string
	Value float64
}

func isKey(t Table, col string) bool { return slices.Contains(t.Key, col) }

func MineProfiles(t Table) []Fact {
	var out []Fact
	for ic := range t.Columns {
		c := &t.Columns[ic]
		if c.Masked || isKey(t, c.Name) || c.NonNullCount < MinSupport {
			continue
		}
		if f, ok := mineConcentration(t, *c); ok {
			out = append(out, f)
		}
		if f, ok := mineRepeatedText(t, *c); ok {
			out = append(out, f)
		}
		if f, ok := mineOutlier(t, *c); ok {
			out = append(out, f)
		}
		if f, ok := mineSpike(t, *c); ok {
			out = append(out, f)
		}
	}
	return out
}

func isFreeText(c dataset.ColumnProfile) bool {
	return c.Type == "string" && float64(c.DistinctCount) > 0.3*float64(c.NonNullCount)
}

func mineConcentration(t Table, c dataset.ColumnProfile) (Fact, bool) {
	if len(c.TopValues) == 0 || c.DistinctCount < 3 || isFreeText(c) || strings.HasSuffix(c.Name, "_id") {
		return Fact{}, false
	}
	top := c.TopValues[0]
	share := float64(top.Count) / float64(c.NonNullCount)
	overEven := share * float64(c.DistinctCount)
	if share < MinConcentrate || overEven < MinOverEven || share > 0.95 || isZeroMoney(c, top.Value) {
		return Fact{}, false
	}
	finding := fmt.Sprintf("%s of %s rows have %s %q (%s of %s rows)", percent(share), t.Dataset, words(c.Name), top.Value, count(top.Count), count(c.NonNullCount))
	if even := percent(1 / float64(c.DistinctCount)); even != "0.0%" {
		finding += "; an even spread would give " + even
	}
	return Fact{
		Kind: "concentration", Dataset: t.Dataset, Columns: []string{c.Name},
		Question: fmt.Sprintf("Why does %s %q hold %s of %s rows, when %s has %d values?", words(c.Name), top.Value, percent(share), t.Dataset, words(c.Name), c.DistinctCount),
		Finding:  finding + ".",
		Score:    overEven * share, Support: top.Count, Chart: topBars(c), Action: "explain",
	}, true
}

func mineRepeatedText(t Table, c dataset.ColumnProfile) (Fact, bool) {
	if !isFreeText(c) || len(c.TopValues) == 0 || strings.HasSuffix(c.Name, "_id") {
		return Fact{}, false
	}
	top := c.TopValues[0]
	if top.Count < MinRepeatedText || len(top.Value) < MinTextLength {
		return Fact{}, false
	}
	return Fact{
		Kind: "repeated_text", Dataset: t.Dataset, Columns: []string{c.Name},
		Question: fmt.Sprintf("Who wrote the same %s %q %s times?", words(c.Name), clip(top.Value), count(top.Count)),
		Finding:  fmt.Sprintf("The %s %q appears %s times in %s, though most values are unique.", words(c.Name), clip(top.Value), count(top.Count), t.Dataset),
		Score:    float64(top.Count) / MinRepeatedText, Support: top.Count, Chart: topBars(c), Action: "check",
	}, true
}

func mineSpike(t Table, c dataset.ColumnProfile) (Fact, bool) {
	if c.Charts == nil || len(c.Charts.RowsPerDay) < 14 {
		return Fact{}, false
	}
	days := c.Charts.RowsPerDay
	counts := make([]int64, len(days))
	for i, d := range days {
		counts[i] = d.Count
	}
	slices.Sort(counts)
	median := float64(counts[len(counts)/2])
	peak := slices.MaxFunc(days, func(a, b dataset.DayCount) int { return int(a.Count - b.Count) })
	if median <= 0 || float64(peak.Count)/median < MinSpike {
		return Fact{}, false
	}
	ratio := float64(peak.Count) / median
	return Fact{
		Kind: "spike", Dataset: t.Dataset, Columns: []string{c.Name},
		Question: fmt.Sprintf("What happened on %s, when %s had %.0fx its usual daily rows?", peak.Day, t.Dataset, ratio),
		Finding:  fmt.Sprintf("%s has %d rows by %s on %s; the median day has %.0f.", t.Dataset, peak.Count, words(c.Name), peak.Day, median),
		Score:    ratio / MinSpike, Support: peak.Count, Action: "explain",
	}, true
}

func topBars(c dataset.ColumnProfile) []Bar {
	var out []Bar
	for _, v := range c.TopValues[:min(8, len(c.TopValues))] {
		out = append(out, Bar{Label: clip(v.Value), Value: float64(v.Count)})
	}
	return out
}

func words(col string) string { return strings.ReplaceAll(col, "_", " ") }

func percent(x float64) string { return fmt.Sprintf("%.1f%%", 100*x) }

func clip(s string) string {
	if r := []rune(s); len(r) > 60 {
		return string(r[:60]) + "..."
	}
	return s
}

func count(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

const MinOutlier = 50.0

func mineOutlier(t Table, c dataset.ColumnProfile) (Fact, bool) {
	if c.Mean == nil || c.Max == nil || *c.Mean <= 0 || c.DistinctCount <= 10 || strings.HasSuffix(c.Name, "_id") {
		return Fact{}, false
	}
	top, err := strconv.ParseFloat(*c.Max, 64)
	if err != nil || top/(*c.Mean) < MinOutlier {
		return Fact{}, false
	}
	ratio := top / *c.Mean
	return Fact{
		Kind: "outlier", Dataset: t.Dataset, Columns: []string{c.Name},
		Question: fmt.Sprintf("Which %s rows have %s up to %s, %.0fx the average of %s?", t.Dataset, words(c.Name), plainNumber(top), ratio, plainNumber(*c.Mean)),
		Finding:  fmt.Sprintf("The largest %s in %s is %s; the average is %s.", words(c.Name), t.Dataset, plainNumber(top), plainNumber(*c.Mean)),
		Score:    1 + ratio/1000, Support: c.NonNullCount, Action: "check",
	}, true
}

var moneyName = regexp.MustCompile(`(?i)amount|balance|price|total|payment|spend|revenue|value|sodu`)

// isZeroMoney says a money column is mostly 0, which is normal in payments (a balance after a cash-out) and tells nobody anything.
func isZeroMoney(c dataset.ColumnProfile, top string) bool {
	v, err := strconv.ParseFloat(top, 64)
	return err == nil && v == 0 && moneyName.MatchString(c.Name)
}

// plainNumber writes 13733576 as "13,733,576" and 4.25 as "4.25", never in E notation.
func plainNumber(v float64) string {
	if math.Abs(v) >= 100 {
		return count(int64(math.Round(v)))
	}
	return strconv.FormatFloat(v, 'f', 2, 64)
}
