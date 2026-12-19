package analyst

import (
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// Bands are the spec 46 noise bands at the cut, by plan measure: the range of year-on-year changes over the months
// before the cut, read from the month cells for rows, sums and means. A measure with too few such months has none.
func Bands(cells []Cell, cut string) map[string]cube.Band {
	if len(cut) < 7 {
		return nil
	}
	series := map[string]cube.Series{}
	add := func(measure, month string, v float64) {
		s, ok := series[measure]
		if !ok {
			s = cube.Series{V: map[string]float64{}}
		}
		s.Months, s.V[month] = append(s.Months, month), v
		series[measure] = s
	}
	for _, c := range cells {
		if c.Grain != GrainMonth || c.Rows == 0 {
			continue
		}
		add("rows", c.At, float64(c.Rows))
		for name, v := range c.Values {
			add("sum:"+name, c.At, v)
			add("mean:"+name, c.At, v/float64(c.Rows))
		}
	}
	out := map[string]cube.Band{}
	for m, s := range series {
		if e, ok := cube.TestChange(s, cut[:7]); ok {
			out[m] = e.Band
		}
	}
	return out
}
