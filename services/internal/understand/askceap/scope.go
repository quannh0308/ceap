package askceap

import (
	"slices"
	"strconv"
	"strings"
)

// Column is one column a plan may name, with what code knows about it.
type Column struct {
	Name     string   `json:"name"`
	Words    string   `json:"words,omitempty"`
	Type     string   `json:"type"`
	Distinct int64    `json:"distinct,omitempty"`
	Values   []string `json:"values,omitempty"`
	Unit     string   `json:"unit,omitempty"`
	Hidden   bool     `json:"-"`
	Time     bool     `json:"time,omitempty"`
	// DayNumber says the time column holds days as yyyymmdd numbers, such as 20230101.
	DayNumber bool `json:"-"`
	// Full says the column holds a value on every row, so a count of it is a count of rows.
	Full bool `json:"-"`
	// Means is the meaning CEAP stored for the column when it read the table, such as "number of items purchased".
	Means string `json:"-"`
}

// Bool says whether the column holds true and false.
func (c Column) Bool() bool { return strings.EqualFold(c.Type, "boolean") }

// Flag says whether the column holds only true and false, or only 0 and 1, so that its mean is a share of rows.
func (c Column) Flag() bool {
	if c.Bool() {
		return true
	}
	if !c.Number() || c.Distinct > 2 {
		return false
	}
	for _, v := range c.Values {
		if v != "0" && v != "1" {
			return false
		}
	}
	return len(c.Values) > 0 || strings.HasPrefix(strings.ToLower(c.Name), "is_") || strings.HasPrefix(strings.ToLower(c.Name), "has_")
}

// Number says whether the column holds numbers.
func (c Column) Number() bool {
	t := strings.ToLower(c.Type)
	return strings.Contains(t, "int") || strings.Contains(t, "double") || strings.Contains(t, "float") || strings.Contains(t, "decimal")
}

// Table is one table a plan may read: a family dataset's cube or its base table at the current version.
type Table struct {
	Name     string            `json:"name"`
	Dataset  string            `json:"dataset"`
	Version  int               `json:"version"`
	Cube     bool              `json:"cube"`
	Shape    string            `json:"shape,omitempty"`
	Noun     string            `json:"noun,omitempty"`
	Columns  []Column          `json:"columns"`
	Measures []string          `json:"measures,omitempty"`
	Units    map[string]string `json:"units,omitempty"`
	Rules    string            `json:"-"`
	// Counts are the label and payment counts this cube keeps: outcome, card or cash.
	Counts []string `json:"counts,omitempty"`
	Bytes  int64    `json:"-"`
	Rows   int64    `json:"rows,omitempty"`
	// Amount and Distance are the cube plan's money and distance sums, the inputs of the derived measures.
	Amount   string   `json:"-"`
	Distance string   `json:"-"`
	Derived  []string `json:"derived,omitempty"`
	// ByValue are the columns the by_value grain counts by value: its kind filter names one of them.
	ByValue []string `json:"byValue,omitempty"`
	// Grains are the grains the cube holds rows for, as a query on it found; nil when it was not read.
	Grains []string `json:"-"`
	// Outcome names the label the outcome count counts, such as fraud or churn.
	Outcome string `json:"outcome,omitempty"`
	// Copies is how many copies of one window the data repeats, as the cube found; 0 when it does not repeat.
	Copies int `json:"-"`
	// Time is the column a cube cuts its time keys from.
	Time string `json:"-"`
	// People is the column whose distinct values are the people a base table counts, such as a customer's unique id.
	People string `json:"people,omitempty"`
	// PeopleFree says no row of the table belongs to a person, such as a weather reading: its groups keep no 20-row
	// floor. False, the default, keeps the floor.
	PeopleFree bool `json:"-"`
	// MainTime is the table's own time column, such as an order's purchase time; a filter on another time column says
	// which one it read.
	MainTime string `json:"-"`
	// Keys are the base columns a cube's keys hold, by key: on a log cube kind holds the level, band the template and
	// extra the source, and text names the base column that holds a template's words when band holds its id.
	Keys map[string]string `json:"-"`
	// Series and Reading are a measurement table's columns, found when CEAP profiled it: Series says what each row's
	// Reading measures, such as element TMAX for data_value 339, so a reading is read only within one series.
	Series  string `json:"series,omitempty"`
	Reading string `json:"reading,omitempty"`
	// Place is the column a measurement table's readings come from, such as its station, and PlaceNoun what one of its
	// values is, found when CEAP profiled it: a count of stations counts its distinct values.
	Place     string `json:"-"`
	PlaceNoun string `json:"-"`
	// Label is the column the family's label reads as its outcome, such as churn, and Positive the value that marks
	// it, such as true: found when CEAP mined the family.
	Label    string `json:"label,omitempty"`
	Positive string `json:"positive,omitempty"`
	// Rare are the values the profile holds under the 20-row floor of a table of people, by column: never shown to the
	// model, only checked against the question.
	Rare map[string][]string `json:"-"`
	// Links are the family tables a base table borrows columns from by their keys, such as the order's purchase time
	// and the product's category on an order line; their columns are listed among the table's own.
	Links []Lookup `json:"-"`
}

// linkOf is the link a base-table column is borrowed from, with the alias its SQL reads it by: z, then z2, z3.
func (t *Table) linkOf(name string) (*Lookup, string, bool) {
	for i := range t.Links {
		if slices.ContainsFunc(t.Links[i].Columns, func(c Column) bool { return c.Name == name }) {
			return &t.Links[i], linkAlias(i), true
		}
	}
	return nil, "", false
}

func linkAlias(i int) string {
	if i == 0 {
		return "z"
	}
	return "z" + strconv.Itoa(i+1)
}

// linked says whether a base-table column is borrowed from one of the table's links.
func (t *Table) linked(name string) bool {
	_, _, ok := t.linkOf(name)
	return ok
}

// Column finds a column of the table by name.
func (t *Table) Column(name string) (Column, bool) {
	i := slices.IndexFunc(t.Columns, func(c Column) bool { return c.Name == name })
	if i < 0 {
		return Column{}, false
	}
	return t.Columns[i], true
}

// Lookup is one outside source a cube plan may join: zones on place, weather or holidays on day.
type Lookup struct {
	Name    string   `json:"name"`
	Dataset string   `json:"dataset"`
	Version int      `json:"version"`
	On      string   `json:"on"`
	Key     string   `json:"-"`
	Columns []Column `json:"columns"`
	// Prefix is put before each source column's name, as dropoff_ in dropoff_zone, when one table links the same
	// source twice.
	Prefix string `json:"-"`
}

// Scope is everything a free ask on one family may read, at the current versions.
type Scope struct {
	Family      string   `json:"family"`
	Unit        string   `json:"-"`
	Tables      []Table  `json:"tables"`
	Lookups     []Lookup `json:"lookups,omitempty"`
	CubeAt      string   `json:"-"`
	RuleHash    string   `json:"-"`
	Fingerprint string   `json:"-"`
	DataDate    string   `json:"-"`
	// DataDates are each table's latest date by its own time column, so an answer names the date of the table it read.
	DataDates map[string]string `json:"-"`
}

// DateOf is the latest date of the data a table holds, by the table's own time column, else the scope's.
func (s *Scope) DateOf(dataset string) string {
	if d, ok := s.DataDates[dataset]; ok {
		return d
	}
	return s.DataDate
}

func (s *Scope) table(name string) (*Table, bool) {
	for i := range s.Tables {
		if s.Tables[i].Name == name {
			return &s.Tables[i], true
		}
	}
	return nil, false
}

// twinsOf are the datasets of the scope's other base tables whose one row is the same thing as one row of t.
func (s *Scope) twinsOf(t *Table) []string {
	var out []string
	for i := range s.Tables {
		o := &s.Tables[i]
		same := t.Noun != "" && strings.EqualFold(o.Noun, t.Noun) || !t.Cube && sameColumns(t, o)
		if !o.Cube && o.Dataset != t.Dataset && same && !slices.Contains(out, o.Dataset) {
			out = append(out, o.Dataset)
		}
	}
	return out
}

// sameColumns says whether two tables hold the same columns, at least three of them, by name: one table is another's
// slice or superset, such as one station's readings beside every station's.
func sameColumns(a, b *Table) bool {
	names := func(t *Table) []string {
		var out []string
		for _, c := range t.Columns {
			if !strings.HasPrefix(c.Name, "_") {
				out = append(out, c.Name)
			}
		}
		slices.Sort(out)
		return out
	}
	x := names(a)
	return len(x) >= 3 && slices.Equal(x, names(b))
}

func (s *Scope) lookup(name string) (*Lookup, bool) {
	for i := range s.Lookups {
		if s.Lookups[i].Name == name {
			return &s.Lookups[i], true
		}
	}
	return nil, false
}

// Datasets are every dataset the scope reads, for the reach checks.
func (s *Scope) Datasets() []string {
	var out []string
	for i := range s.Tables {
		out = append(out, s.Tables[i].Dataset)
	}
	for i := range s.Lookups {
		out = append(out, s.Lookups[i].Dataset)
	}
	for i := range s.Tables {
		for _, l := range s.Tables[i].Links {
			out = append(out, l.Dataset)
		}
	}
	slices.Sort(out)
	return slices.Compact(out)
}
