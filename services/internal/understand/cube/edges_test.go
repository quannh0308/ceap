package cube

import (
	"strings"
	"testing"
)

func TestATrendLineLeavesOutAPartPeriodAtEitherEdge(t *testing.T) {
	cases := []struct {
		rows    []float64
		lo, hi  int
		trimmed bool
	}{
		{[]float64{6, 900, 1100, 1000, 1}, 1, 3, true},
		{[]float64{800, 900, 1100, 1000}, 0, 3, false},
		{[]float64{2, 3, 5000}, 0, 2, false},
		{[]float64{40, 4000}, 0, 1, false},
	}
	for _, c := range cases {
		lo, hi, trimmed := FullPeriods(c.rows)
		if lo != c.lo || hi != c.hi || trimmed != c.trimmed {
			t.Fatalf("FullPeriods(%v) = %d %d %v, want %d %d %v", c.rows, lo, hi, trimmed, c.lo, c.hi, c.trimmed)
		}
	}
}

func TestAVolumeLineSaysThePartMonthsItLeftOut(t *testing.T) {
	cells := Cells{Rows: []Cell{{Key: []string{"2023-03"}, N: map[string]float64{"rows": 12}}, {Key: []string{"2023-04"}, N: map[string]float64{"rows": 2100}},
		{Key: []string{"2023-05"}, N: map[string]float64{"rows": 2400}}, {Key: []string{"2023-06"}, N: map[string]float64{"rows": 3}}}}
	st := txVolume(Plan{Noun: "booking"}, cells, "month")
	if !strings.Contains(st.Text, "go from 2,100 in month 2023-04 to 2,400 in month 2023-05") || !strings.Contains(st.Text, "only part of month 2023-03 and month 2023-06") {
		t.Fatalf("got %q", st.Text)
	}
}
