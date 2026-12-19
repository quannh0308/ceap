package askceap

import (
	"fmt"
	"slices"
)

const (
	KindDerived     = "derived"
	DerivedPrefix   = KindDerived + ":"
	DurationMeasure = "_duration"
	FarePerMile     = "fare_per_mile"
	FarePerMinute   = "fare_per_minute"
	SpeedMPH        = "speed_mph"
)

// Derived is one measure from the closed list: a ratio of two cube sums times a scale, in a fixed unit.
type Derived struct {
	ID    string
	Unit  string
	Words string
	Scale float64
	Top   func(t *Table) string
	Under func(t *Table) string
}

func amountOf(t *Table) string   { return t.Amount }
func distanceOf(t *Table) string { return t.Distance }
func durationOf(*Table) string   { return DurationMeasure }

var derivedMeasures = []Derived{
	{ID: FarePerMile, Unit: "USD a mile", Words: "the fare per mile", Scale: 1, Top: amountOf, Under: distanceOf},
	{ID: FarePerMinute, Unit: "USD a minute", Words: "the fare per minute", Scale: 60, Top: amountOf, Under: durationOf},
	{ID: SpeedMPH, Unit: "mph", Words: "the trip speed", Scale: 3600, Top: distanceOf, Under: durationOf},
}

// DerivedIDs are the ids of the closed list, in its order.
func DerivedIDs() []string {
	out := make([]string, 0, len(derivedMeasures))
	for _, d := range derivedMeasures {
		out = append(out, d.ID)
	}
	return out
}

// DerivedOf finds a derived measure of the closed list by id.
func DerivedOf(id string) (Derived, bool) {
	i := slices.IndexFunc(derivedMeasures, func(d Derived) bool { return d.ID == id })
	if i < 0 {
		return Derived{}, false
	}
	return derivedMeasures[i], true
}

// sums are the two cube sums the measure divides, empty when the table lacks the column the measure needs.
func (d Derived) sums(t *Table) (top, under string, ok bool) {
	top, under = d.Top(t), d.Under(t)
	ok = top != "" && under != "" && slices.Contains(t.Measures, top) && slices.Contains(t.Measures, under)
	return top, under, ok
}

// Value is the measure from its two sums, and false when the divisor is zero: no value, never infinity.
func (d Derived) Value(top, under float64) (float64, bool) {
	if under <= 0 {
		return 0, false
	}
	return d.Scale * top / under, true
}

// DerivedFor are the ids a table can compute: a cube that keeps both sums of each.
func DerivedFor(t *Table) []string {
	var out []string
	if !t.Cube {
		return out
	}
	for _, d := range derivedMeasures {
		if _, _, ok := d.sums(t); ok {
			out = append(out, d.ID)
		}
	}
	return out
}

func (c *Checked) checkDerived(id string) error {
	d, ok := DerivedOf(id)
	if !ok {
		return refuse("derived measure %q is not one of %v", id, DerivedIDs())
	}
	if _, _, ok := d.sums(c.Table); !ok {
		return refuse("%s keeps no sums for derived:%s", c.Table.Name, id)
	}
	return nil
}

// fakedRatio names the derived measure a share of two sums stands in for, or two sums of other units.
func (c *Checked) fakedRatio(a, b string) error {
	ka, aa := measureKind(a)
	kb, ab := measureKind(b)
	if ka != "sum" || kb != "sum" || aa[0] == ab[0] {
		return nil
	}
	for _, d := range derivedMeasures {
		if top, under, ok := d.sums(c.Table); ok && top == aa[0] && under == ab[0] {
			return refuse("share:%s/%s is a ratio, not a share; use derived:%s", a, b, d.ID)
		}
	}
	ua, ub := c.Table.Units[aa[0]], c.Table.Units[ab[0]]
	if ua != "" && ub != "" && ua != ub {
		return refuse("share:%s/%s divides %s by %s; a share needs one unit", a, b, ua, ub)
	}
	return nil
}

func (c *Checked) derivedExprs(m Measure, id string) []string {
	d, _ := DerivedOf(id)
	top, under, _ := d.sums(c.Table)
	return []string{cubeSum(top) + " AS " + quote(m.Name+"__a"), cubeSum(under) + " AS " + quote(m.Name+"__b")}
}

func (c *Checked) derivedOrder(id string) string {
	d, _ := DerivedOf(id)
	top, under, _ := d.sums(c.Table)
	return fmt.Sprintf("%g * CAST(%s AS double) / nullif(%s, 0)", d.Scale, cubeSum(top), cubeSum(under))
}

func readDerived(g Group, name, id string, r []string, i int) {
	d, _ := DerivedOf(id)
	if v, ok := d.Value(number(r, i), number(r, i+1)); ok {
		g.Values[name] = v
	}
}

func derivedUnit(id string) string {
	d, _ := DerivedOf(id)
	return d.Unit
}
