package recipefeatures

import (
	"fmt"
	"math"
	"slices"
)

// HistoryItem is one history key's earlier rows as the batch serve job stored them: every row within the longest
// window of the key's newest row, oldest first, and the newest time before them.
type HistoryItem struct {
	Rows   []HistoryRow `json:"rows"`
	Before *float64     `json:"before,omitempty"`
	// Cut says the batch kept only the newest rows, so counts over the longest windows may be low.
	Cut bool `json:"cut,omitempty"`
}

// HistoryRow is one earlier row: its time in seconds, its amounts and its distinct values; a null is absent.
type HistoryRow struct {
	T        float64            `json:"t"`
	Amounts  map[string]float64 `json:"a,omitempty"`
	Distinct map[string]string  `json:"d,omitempty"`
}

// Features are the h_ features at time at, as Spark's windows count them: the rows from at minus d days to one second
// before at, and the days since the newest row before at. Sums, means and maxima of no value are NaN, as nulls are.
func (h *History) Features(item *HistoryItem, at float64) map[string]float64 {
	out := map[string]float64{}
	if h == nil {
		return out
	}
	var rows []HistoryRow
	var before *float64
	if item != nil {
		rows, before = item.Rows, item.Before
		slices.SortStableFunc(rows, func(a, b HistoryRow) int { return compareFloat(a.T, b.T) })
	}
	for _, d := range h.Windows {
		h.window(out, windowRows(rows, at-float64(d)*DAY, at-1), d)
	}
	out["h_days_since_prev"] = daysSincePrev(rows, before, at)
	return out
}

// window writes the counts, sums, means, maxima and distinct counts of the rows in one window.
func (h *History) window(out map[string]float64, in []HistoryRow, d int) {
	out[fmt.Sprintf("h_n_%dd", d)] = float64(len(in))
	for _, a := range h.Amounts {
		sum, n, top := 0.0, 0, math.Inf(-1)
		for _, r := range in {
			if v, ok := r.Amounts[a]; ok && !math.IsNaN(v) {
				sum, n, top = sum+v, n+1, math.Max(top, v)
			}
		}
		name := SafeName(a)
		if n == 0 {
			sum, top = math.NaN(), math.NaN()
		}
		out[fmt.Sprintf("h_sum_%s_%dd", name, d)] = sum
		out[fmt.Sprintf("h_avg_%s_%dd", name, d)] = sum / float64(n)
		out[fmt.Sprintf("h_max_%s_%dd", name, d)] = top
	}
	for _, c := range h.Distinct {
		seen := map[string]bool{}
		for _, r := range in {
			if v, ok := r.Distinct[c]; ok {
				seen[v] = true
			}
		}
		out[fmt.Sprintf("h_distinct_%s_%dd", SafeName(c), d)] = float64(len(seen))
	}
}

func windowRows(rows []HistoryRow, lo, hi float64) []HistoryRow {
	var in []HistoryRow
	for _, r := range rows {
		if r.T >= lo && r.T <= hi {
			in = append(in, r)
		}
	}
	return in
}

func daysSincePrev(rows []HistoryRow, before *float64, at float64) float64 {
	prev := math.NaN()
	if before != nil && *before <= at-1 {
		prev = *before
	}
	for _, r := range rows {
		if r.T < at && (math.IsNaN(prev) || r.T > prev) {
			prev = r.T
		}
	}
	return (at - prev) / DAY
}

func compareFloat(a, b float64) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}
