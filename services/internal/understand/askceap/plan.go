// Package askceap answers a free-text question about a family: a typed query plan that code checks, renders as SQL,
// runs and turns into numbers and number phrases. The model picks the plan and writes the words around the numbers.
package askceap

import (
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	PlanFormat   = 20
	MaxLimit     = 100
	MaxValues    = 1000
	MaxTextValue = 200
	JoinZones    = "zones"
	JoinWeather  = "weather"
	JoinHolidays = "holidays"
	GroupYear    = "year"
	GrainByValue = "by_value"
)

// Plan is what the model returns for a free ask that new SQL answers.
type Plan struct {
	Table    string    `json:"table"`
	Grain    string    `json:"grain,omitempty"`
	Join     string    `json:"join,omitempty"`
	Measures []Measure `json:"measures"`
	Groups   []string  `json:"groups,omitempty"`
	Filters  []Filter  `json:"filters,omitempty"`
	Order    []Order   `json:"order,omitempty"`
	Limit    int       `json:"limit"`
}

// Measure is one number a plan reads, by its name in the answer. On a cube table Measure is rows, clean_rows,
// outcome, card, cash, sum:<m>, mean:<m>, share:<a>/<b> or quantile:<m>:<q>; on a base table it is count, sum, avg,
// min, max or approx_percentile:<q>, of Column.
type Measure struct {
	Name    string `json:"name"`
	Measure string `json:"measure"`
	Column  string `json:"column,omitempty"`
}

// Filter keeps the rows whose column holds the value; Op is =, !=, in, <, <=, >, >=, between or contains.
type Filter struct {
	Column string `json:"column"`
	Op     string `json:"op"`
	Value  any    `json:"value"`
	// Asked is the question's own word the plan quotes for a filter on the family's label, such as left for churn.
	Asked string `json:"asked,omitempty"`
}

type Order struct {
	Column string `json:"column"`
	Desc   bool   `json:"desc,omitempty"`
}

// Grain is one grain of a cube shape and the key columns it keeps.
type Grain struct {
	Name   string
	Keys   []string
	Digest bool
	ByKind bool
}

var shapeGrains = map[string][]Grain{
	cube.ShapeTrip: {
		{Name: "base", Keys: []string{"month", "hour", "day_type", "place", "extra"}},
		{Name: "month", Keys: []string{"month"}, Digest: true},
		{Name: "hour_day", Keys: []string{"hour", "day_type"}},
		{Name: "place_band", Keys: []string{"place", "day_type", "extra"}},
		{Name: "day", Keys: []string{"day", "day_type"}},
		{Name: "place_day", Keys: []string{"day", "day_type", "place", "extra"}},
		{Name: "by_value", Keys: []string{"month", "kind", "band"}, ByKind: true},
	},
	cube.ShapeTransaction: {
		{Name: "base", Keys: []string{"month", "day", "hour", "kind", "band"}},
		{Name: "day", Keys: []string{"month", "day"}, Digest: true},
		{Name: "type", Keys: []string{"kind"}, Digest: true},
		{Name: "band", Keys: []string{"band"}, Digest: true},
		{Name: "total", Keys: nil, Digest: true},
		{Name: "by_value", Keys: []string{"month", "kind", "band"}, ByKind: true},
	},
	cube.ShapeLog: {
		{Name: "base", Keys: []string{"day", "hour", "kind", "band", "extra"}, Digest: true},
		{Name: "hour_level", Keys: []string{"day", "hour", "kind"}, Digest: true},
		{Name: "template", Keys: []string{"kind", "band"}, Digest: true},
		{Name: "by_value", Keys: []string{"month", "kind", "band"}, ByKind: true},
	},
	cube.ShapeSnapshot: {
		{Name: "base", Keys: []string{"kind", "band"}, ByKind: true},
		{Name: "segment", Keys: []string{"kind", "band", "extra"}, ByKind: true},
		{Name: "by_value", Keys: []string{"kind", "band"}, ByKind: true},
	},
}

// GrainsOf are the grains a plan may read on a cube of this shape.
func GrainsOf(shape string) []Grain { return shapeGrains[shape] }

// grains are the grains of the table's shape that its cube holds rows for; all of them when the cube was not read.
func (t *Table) grains() []Grain {
	all := GrainsOf(t.Shape)
	if t.Grains == nil {
		return all
	}
	return slices.DeleteFunc(slices.Clone(all), func(g Grain) bool { return !slices.Contains(t.Grains, g.Name) })
}

func (t *Table) grain(name string) (Grain, bool) {
	gs := t.grains()
	i := slices.IndexFunc(gs, func(g Grain) bool { return g.Name == name })
	if i < 0 {
		return Grain{}, false
	}
	return gs[i], true
}

func (t *Table) grainNames() string {
	var names []string
	for _, g := range t.grains() {
		names = append(names, g.Name)
	}
	return strings.Join(names, ", ")
}

var cubeCounts = []string{"rows", "clean_rows", "outcome", "card", "cash"}

var baseAggregates = []string{"count", "sum", "avg", "min", "max", "approx_percentile"}

// measureKind splits a measure into its kind and its arguments: "share:a/b" is share with a and b.
func measureKind(m string) (kind string, args []string) {
	kind, rest, _ := strings.Cut(m, ":")
	switch kind {
	case "share":
		a, b, _ := strings.Cut(rest, "/")
		return kind, []string{a, b}
	case "quantile":
		col, q, _ := strings.Cut(rest, ":")
		return kind, []string{col, q}
	case "approx_percentile", "sum", "mean", KindDerived, KindDistinct:
		return kind, []string{rest}
	}
	return kind, nil
}

func lookupColumn(c string) (join, column string, ok bool) {
	join, column, ok = strings.Cut(c, ".")
	return join, column, ok && (join == JoinZones || join == JoinWeather || join == JoinHolidays)
}

// timeCut splits a base-table time group, such as day:pickup_datetime, into its cut and its column.
func timeCut(g string) (cut, column string, ok bool) {
	cut, column, ok = strings.Cut(g, ":")
	return cut, column, ok && (cut == "hour" || cut == "day" || cut == "month" || cut == "year")
}
