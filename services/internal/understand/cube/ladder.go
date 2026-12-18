package cube

import (
	"fmt"
	"math"
	"slices"
	"strconv"
)

const (
	StepShare      = 0.05
	StepMonths     = 3
	PostMonths     = 4
	PreMonths      = 12
	MinPreMonths   = 6
	TrendShare     = 0.75
	StartBelow     = 0.01
	StartAbove     = 0.5
	InForceShare   = 0.5
	ChangeStep     = "step"
	ChangeStart    = "start"
	ReadInside     = "inside"
	ReadTrend      = "trend"
	ReadOutside    = "outside"
	monthsPerYear  = 12
	minMonthLength = 7
)

// Series is one number per month, "2012-09" first to last.
type Series struct {
	Months []string
	V      map[string]float64
}

func monthly(cells Cells, value func(Cell) float64) Series {
	s := Series{V: map[string]float64{}}
	for _, c := range cells.Rows {
		if len(c.Key) == 0 || len(c.Key[0]) < minMonthLength {
			continue
		}
		s.Months = append(s.Months, c.Key[0])
		s.V[c.Key[0]] = value(c)
	}
	slices.Sort(s.Months)
	return s
}

// shift is the month n months after m ("2012-09" + -12 = "2011-09").
func shift(m string, n int) string {
	y, err1 := strconv.Atoi(m[:4])
	mo, err2 := strconv.Atoi(m[5:7])
	if err1 != nil || err2 != nil {
		return ""
	}
	t := y*monthsPerYear + mo - 1 + n
	return fmt.Sprintf("%04d-%02d", t/monthsPerYear, t%monthsPerYear+1)
}

// Change is a dated change CEAP found in a price or rule column: a step in its value or the month a charge starts.
type Change struct {
	Kind   string
	Month  string
	Before float64
	After  float64
}

func mean(s Series, months []string) (float64, bool) {
	var sum float64
	n := 0
	for _, m := range months {
		if v, ok := s.V[m]; ok {
			sum += v
			n++
		}
	}
	if n == 0 {
		return 0, false
	}
	return sum / float64(n), n == len(months)
}

func window(m string, from, to int) []string {
	out := make([]string, 0, to-from)
	for i := from; i < to; i++ {
		out = append(out, shift(m, i))
	}
	return out
}

// FindSteps finds the months a value steps by more than 5% and stays: the mean of the next 3 months against the
// mean of the 3 before, with each of the next 3 past the step. It keeps the largest step in any 3 months.
func FindSteps(s Series) []Change {
	var out []Change
	for _, m := range s.Months {
		prev, ok := s.V[shift(m, -1)]
		if !ok || !steps(s, m) {
			continue
		}
		c := Change{Kind: ChangeStep, Month: m, Before: prev, After: s.V[m]}
		if n := len(out); n > 0 && shift(out[n-1].Month, StepMonths) > m {
			if math.Abs(c.After/c.Before-1) > math.Abs(out[n-1].After/out[n-1].Before-1) {
				out[n-1] = c
			}
			continue
		}
		out = append(out, c)
	}
	return out
}

// steps is whether the value steps at m by more than 5% and each of the next 3 months stays past the step.
func steps(s Series, m string) bool {
	before, ok1 := mean(s, window(m, -StepMonths, 0))
	after, ok2 := mean(s, window(m, 0, StepMonths))
	if !ok1 || !ok2 || before == 0 || math.Abs(after/before-1) <= StepShare {
		return false
	}
	for _, x := range window(m, 0, StepMonths) {
		if math.Abs(s.V[x]/before-1) <= StepShare || (s.V[x] > before) != (after > before) {
			return false
		}
	}
	return true
}

// FindStart finds the month a charge starts: under 1% of rows before it, over half of rows in each of the next 3.
func FindStart(s Series) (Change, bool) {
	for _, m := range s.Months {
		before, ok1 := mean(s, window(m, -StepMonths, 0))
		if !ok1 || before >= StartBelow {
			continue
		}
		starts := true
		for _, x := range window(m, 0, StepMonths) {
			if v, ok := s.V[x]; !ok || v <= StartAbove {
				starts = false
			}
		}
		if starts {
			return Change{Kind: ChangeStart, Month: m, Before: before, After: s.V[m]}, true
		}
	}
	return Change{}, false
}

// Effect is the change test of one outcome series around one change: the year-on-year change after it against
// the band of year-on-year changes in the 12 months before.
type Effect struct {
	Band     Band
	PostPct  float64
	Post     []string
	Reading  string
	SameSide int
	PreN     int
}

func yoy(s Series, m string) (float64, bool) {
	v, ok1 := s.V[m]
	prev, ok2 := s.V[shift(m, -monthsPerYear)]
	if !ok1 || !ok2 || prev == 0 {
		return 0, false
	}
	return v/prev - 1, true
}

// TestChange compares the outcome in the 4 months from the change against the same months a year earlier, with the
// noise band from the 12 months before; false when the data holds fewer than 6 such months before.
func TestChange(s Series, at string) (Effect, bool) {
	var pre []float64
	for _, m := range window(at, -PreMonths, 0) {
		if d, ok := yoy(s, m); ok {
			pre = append(pre, d)
		}
	}
	var now, then float64
	var post []string
	for _, m := range window(at, 0, PostMonths) {
		v, ok1 := s.V[m]
		prev, ok2 := s.V[shift(m, -monthsPerYear)]
		if ok1 && ok2 {
			now, then, post = now+v, then+prev, append(post, m)
		}
	}
	if len(pre) < MinPreMonths || then == 0 {
		return Effect{}, false
	}
	e := Effect{Band: Band{LowPct: round(100*slices.Min(pre), 1), HighPct: round(100*slices.Max(pre), 1), Months: len(pre)},
		PostPct: round(100*(now/then-1), 1), Post: post, PreN: len(pre)}
	for _, d := range pre {
		if (d < 0) == (e.PostPct < 0) && d != 0 {
			e.SameSide++
		}
	}
	switch {
	case e.PostPct >= e.Band.LowPct && e.PostPct <= e.Band.HighPct:
		e.Reading = ReadInside
	case float64(e.SameSide) >= TrendShare*float64(e.PreN):
		e.Reading = ReadTrend
	default:
		e.Reading = ReadOutside
	}
	return e, true
}

// Bound is the X of "no change larger than X% found": the larger absolute end of the band.
func (b Band) Bound() float64 { return math.Max(math.Abs(b.LowPct), math.Abs(b.HighPct)) }
