package askceap

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

var timeAmount = regexp.MustCompile(`(?i)\b(\d+(?:\.\d+)?)\s*(hours?|days?|weeks?|months?|years?)\b`)

// timeScale says how many of a scale's smallest unit one time unit is: hours to weeks on one scale, months and years
// on another, so a conversion is exact.
var timeScale = map[string]struct {
	scale string
	size  float64
}{"hour": {"h", 1}, "day": {"h", 24}, "week": {"h", 168}, "month": {"m", 1}, "year": {"m", 12}}

// timeAmountIn is the asked amount in a column's time unit, such as 60 for "5 years" on a tenure in months.
func timeAmountIn(n float64, asked, unit string) (float64, bool) {
	a, okA := timeScale[singular(strings.ToLower(asked))]
	u, okU := timeScale[singular(strings.ToLower(unit))]
	if !okA || !okU || a.scale != u.scale {
		return 0, false
	}
	return n * a.size / u.size, true
}

// checkTimeAmounts reads a time amount the question names in another unit than the column it filters, as the same
// time in the column's unit: "longer than 5 years" on a tenure in months is tenure > 60. A plan that filters the
// asked number itself on that column is refused, since 5 months is not 5 years.
func (c *Checked) checkTimeAmounts(text string) error {
	for _, m := range timeAmount.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.ParseFloat(m[1], 64)
		for _, f := range c.Plan.Filters {
			if err := c.checkTimeAmount(f, n, m[1], m[2]); err != nil {
				return err
			}
		}
	}
	return nil
}

func (c *Checked) checkTimeAmount(f Filter, n float64, number, asked string) error {
	unit := c.Table.Units[f.Column]
	want, ok := timeAmountIn(n, asked, unit)
	if !ok || want == n || !strings.ContainsAny(f.Op, "<>=") {
		return nil
	}
	for _, v := range filterAny(f) {
		got, isNumber := v.(float64)
		switch {
		case isNumber && got == n:
			return refuse("%s is in %s, so %s %s is %s %s; filter %s %s %s", f.Column, unit, number, asked, formatAmount(want), unit, f.Column, f.Op, formatAmount(want))
		case isNumber && math.Abs(got-want) < 1e-9:
			c.Notes = append(c.Notes, fmt.Sprintf("CEAP read %s %s as %s %s of %s.", number, asked, formatAmount(want), unit, words(f.Column)))
		}
	}
	return nil
}

// timeAmountLiterals are the asked time amounts a filter holds in its column's unit, which name the asked number.
func (c *Checked) timeAmountLiterals(text string, literals map[string]bool) {
	for _, m := range timeAmount.FindAllStringSubmatch(text, -1) {
		n, _ := strconv.ParseFloat(m[1], 64)
		for _, f := range c.Plan.Filters {
			want, ok := timeAmountIn(n, m[2], c.Table.Units[f.Column])
			if !ok {
				continue
			}
			for _, v := range filterAny(f) {
				if got, isNumber := v.(float64); isNumber && math.Abs(got-want) < 1e-9 {
					literals[strings.TrimLeft(m[1], "0")] = true
				}
			}
		}
	}
}

func formatAmount(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
