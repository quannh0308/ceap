package cube

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

const (
	StartNotRecorded = "not_recorded"
	StartMissing     = "missing"
	StartCharge      = "starts"
	StartNotSetWhile = "not_set_while"
	// MinFilledAfter is the least filled share after a start for a column to read as starting then.
	MinFilledAfter = 0.5
	// MaxEmptyInGap is the least empty share of a month inside a gap.
	MinEmptyInGap = 0.99
	// MaxWhileShare is the largest share of rows the value may hold for "not set while" to tell anything.
	MaxWhileShare = 0.5
	// MinStartShare is the least share of a series' rows a start must explain to be named.
	MinStartShare = 0.01
	// MaxZeroBefore is the largest share of values above zero a month may hold before a charge starts.
	MaxZeroBefore = 0.01
	// MinMonthsAfter and MinAfterShare are how long and how large the recorded part must be for a start to read.
	MinMonthsAfter = 3
	MinAfterShare  = 0.1
)

// Start is a field start or an empty pattern the source explains: rows it covers need no data request.
type Start struct {
	Dataset string `json:"dataset"`
	Column  string `json:"column"`
	Kind    string `json:"kind"`
	Text    string `json:"text"`
	Month   string `json:"month,omitempty"`
	Value   string `json:"value,omitempty"`
	Rows    int64  `json:"rows"`
}

type series struct {
	months      []string
	rows, empty []float64
	above       []float64
	hasAbove    bool
}

func monthName(m string) string {
	t, err := time.Parse("2006-01", m)
	if err != nil {
		return m
	}
	return t.Format("Jan 2006")
}

func findStarts(ctx context.Context, q readout.QueryRunner, p Plan) ([]Start, error) {
	out := []Start{}
	grain, keys := timeline(p)
	if len(keys) > 0 && (len(p.Empty) > 0 || len(p.Positive) > 0) {
		values := []Value{col("rows")}
		for _, e := range p.Empty {
			values = append(values, mapValue("empties", e, "e_"+e))
		}
		for _, z := range p.Positive {
			values = append(values, mapValue("above_zero", z, "z_"+z))
		}
		cells, err := readGrain(ctx, q, p, grain, keys, values)
		if err != nil {
			return nil, err
		}
		out = append(out, overallStarts(p, cells)...)
		byValue, err := valueStarts(ctx, q, p)
		if err != nil {
			return nil, err
		}
		out = append(out, byValue...)
	}
	when, err := notSetWhile(ctx, q, p)
	if err != nil {
		return nil, err
	}
	return append(out, when...), nil
}

func seriesOf(cells Cells, empty, above string) series {
	s := series{}
	for _, c := range cells.Rows {
		if c.Key[0] == "" {
			continue
		}
		s.months = append(s.months, c.Key[0])
		s.rows = append(s.rows, c.N["rows"])
		s.empty = append(s.empty, c.N["e_"+empty])
		a, ok := c.N["z_"+above]
		s.above = append(s.above, a)
		s.hasAbove = s.hasAbove || ok
	}
	return s
}

func overallStarts(p Plan, cells Cells) []Start {
	var out []Start
	for _, e := range p.Empty {
		s := seriesOf(cells, e, e)
		if st, ok := startOf(s); ok {
			st.Dataset, st.Column = p.Dataset, e
			st.Text = fmt.Sprintf("Not recorded before %s: %s empty rows.", monthName(st.Month), count(float64(st.Rows)))
			out = append(out, st)
		} else if gap, ok := gapOf(s); ok {
			gap.Dataset, gap.Column = p.Dataset, e
			out = append(out, gap)
		}
	}
	for _, z := range p.Positive {
		if st, ok := chargeStart(seriesOf(cells, z, z)); ok {
			st.Dataset, st.Column = p.Dataset, z
			out = append(out, st)
		}
	}
	return out
}

// startOf is the month a column starts to be recorded: every month before it is mostly empty, every month from
// it on is at least half filled. The rows it explains are all empty rows before it.
func startOf(s series) (Start, bool) {
	filled := func(i int) float64 { return (s.rows[i] - s.empty[i]) / max(s.rows[i], 1) }
	first := -1
	for i := len(s.months) - 1; i >= 0 && filled(i) >= MinFilledAfter; i-- {
		first = i
	}
	if first <= 0 {
		return Start{}, false
	}
	var before, after float64
	for i := range s.months {
		if i >= first {
			after += s.rows[i]
			continue
		}
		if filled(i) >= MinFilledAfter {
			return Start{}, false
		}
		before += s.empty[i]
	}
	if before < MinStartShare*(before+after) || len(s.months)-first < MinMonthsAfter || after < MinAfterShare*(before+after) {
		return Start{}, false
	}
	return Start{Kind: StartNotRecorded, Month: s.months[first], Rows: int64(before)}, true
}

// gapOf is a run of empty months with filled months on both sides: missing from the source files.
func gapOf(s series) (Start, bool) {
	empty := func(i int) bool { return s.rows[i] > 0 && s.empty[i] >= MinEmptyInGap*s.rows[i] }
	filled := func(i int) bool { return s.rows[i] > 0 && s.empty[i] <= (1-MinFilledAfter)*s.rows[i] }
	i := 1
	for i < len(s.months)-1 && (!empty(i) || !filled(i-1)) {
		i++
	}
	if i >= len(s.months)-1 {
		return Start{}, false
	}
	j := i
	for j+1 < len(s.months) && empty(j+1) {
		j++
	}
	if j+1 >= len(s.months) || !filled(j+1) {
		return Start{}, false
	}
	var rows float64
	for k := i; k <= j; k++ {
		rows += s.empty[k]
	}
	span := monthName(s.months[i])
	if j > i {
		span += " to " + monthName(s.months[j])
	}
	return Start{Kind: StartMissing, Month: s.months[i], Rows: int64(rows),
		Text: fmt.Sprintf("Missing from the source files for %s: %s empty rows.", span, count(rows))}, true
}

// chargeStart is a column that holds zero before a month, at most 1% of its values above zero, and mostly positive
// values from that month on.
func chargeStart(s series) (Start, bool) {
	positive := func(i int) float64 { return s.above[i] / max(s.rows[i]-s.empty[i], 1) }
	blank := func(i int) bool { return s.empty[i] >= MinEmptyInGap*s.rows[i] }
	first := -1
	for i := len(s.months) - 1; i >= 0 && (blank(i) || positive(i) >= MinFilledAfter); i-- {
		first = i
	}
	for first >= 0 && first < len(s.months) && blank(first) {
		first++
	}
	if first <= 0 || first >= len(s.months) {
		return Start{}, false
	}
	for i := range first {
		if !blank(i) && positive(i) > MaxZeroBefore {
			return Start{}, false
		}
	}
	return Start{Kind: StartCharge, Month: s.months[first], Text: fmt.Sprintf("Holds only zero before %s and values from then on.", monthName(s.months[first]))}, true
}

// valueStarts finds, per value of a small column, a column not recorded for that value before a month.
func valueStarts(ctx context.Context, q readout.QueryRunner, p Plan) ([]Start, error) {
	if len(p.ByValue) == 0 || len(p.Empty) == 0 || !slices.Contains([]string{ShapeTrip, ShapeTransaction}, p.Shape) {
		return nil, nil
	}
	values := []Value{col("rows")}
	for _, e := range p.Empty {
		values = append(values, mapValue("empties", e, "e_"+e))
	}
	cells, err := readGrain(ctx, q, p, "by_value", []string{"kind", "band", "month"}, values)
	if err != nil {
		return nil, err
	}
	groups := map[[2]string]Cells{}
	for _, c := range cells.Rows {
		k := [2]string{c.Key[0], c.Key[1]}
		g := groups[k]
		g.Rows = append(g.Rows, Cell{Key: []string{c.Key[2]}, N: c.N})
		groups[k] = g
	}
	var out []Start
	for _, e := range p.Empty {
		for k, g := range groups {
			st, ok := startOf(seriesOf(g, e, e))
			if !ok || k[0] == e {
				continue
			}
			out = append(out, Start{Dataset: p.Dataset, Column: e, Kind: StartNotRecorded, Month: st.Month, Value: k[0] + "=" + k[1], Rows: st.Rows,
				Text: fmt.Sprintf("Not recorded by %s %s before %s: %s empty rows.", words(k[0]), k[1], monthName(st.Month), count(float64(st.Rows)))})
		}
	}
	slices.SortFunc(out, func(a, b Start) int { return strings.Compare(a.Column+a.Value, b.Column+b.Value) })
	return out, nil
}

// notSetWhile finds a column empty only where another column holds one value.
func notSetWhile(ctx context.Context, q readout.QueryRunner, p Plan) ([]Start, error) {
	if len(p.When) == 0 || len(p.Empty) == 0 {
		return nil, nil
	}
	values := []Value{col("rows")}
	for _, e := range p.Empty {
		values = append(values, mapValue("empties", e, "e_"+e))
	}
	cells, err := readGrain(ctx, q, p, "when", []string{"kind", "band"}, values)
	if err != nil {
		return nil, err
	}
	var out []Start
	for _, e := range p.Empty {
		best, ok := onlyWhere(cells, e)
		if !ok {
			continue
		}
		n, kind, value := best.N["e_"+e], best.Key[0], best.Key[1]
		out = append(out, Start{Dataset: p.Dataset, Column: e, Kind: StartNotSetWhile, Value: kind + "=" + value, Rows: int64(n),
			Text: fmt.Sprintf("Not set while %s is %s: all %s empty rows have %s %s.", words(kind), value, count(n), words(kind), value)})
	}
	return out, nil
}

// onlyWhere is the column value that holds every empty row of a column, the one with the fewest rows.
func onlyWhere(cells Cells, empty string) (Cell, bool) {
	total, rows := map[string]float64{}, map[string]float64{}
	for _, c := range cells.Rows {
		total[c.Key[0]] += c.N["e_"+empty]
		rows[c.Key[0]] += c.N["rows"]
	}
	var best *Cell
	for i := range cells.Rows {
		c := &cells.Rows[i]
		n := c.N["e_"+empty]
		specific := c.N["rows"] <= MaxWhileShare*rows[c.Key[0]]
		holds := c.Key[0] != empty && n > 0 && n == total[c.Key[0]] && c.Key[1] != "" && specific
		if holds && (best == nil || c.N["rows"] < best.N["rows"]) {
			best = c
		}
	}
	if best == nil {
		return Cell{}, false
	}
	return *best, true
}
