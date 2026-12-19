package analyst

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	MaxBriefTokens = 30000
	charsPerToken  = 4
	MinGroupSize   = 20
	GrainMonth     = "month"
	GrainYear      = "year"
)

// Cell is one month or year of the cube, summed over every other key: its rows and its numbers by name.
type Cell struct {
	Grain  string             `json:"grain"`
	At     string             `json:"at"`
	Rows   int64              `json:"rows"`
	Values map[string]float64 `json:"values,omitempty"`
}

// Group is one judged group of the segments finder, by its centre; it never holds a member.
type Group struct {
	EntityKind string             `json:"entityKind"`
	ID         int                `json:"id"`
	Size       int64              `json:"size"`
	Centre     map[string]float64 `json:"centre"`
}

// Flags are the judged flag counts of the anomaly finder for one entity kind. They hold no key and no label share,
// so a flag idea is checked on a number the analyst did not read.
type Flags struct {
	EntityKind string `json:"entityKind"`
	Flagged    int64  `json:"flagged"`
	Eligible   int64  `json:"eligible"`
}

// Change is one judged change point of the change finder.
type Change struct {
	Measure string  `json:"measure"`
	Grain   string  `json:"grain"`
	At      string  `json:"at"`
	Before  float64 `json:"before"`
	After   float64 `json:"after"`
}

// Shown is one number the story or the Summary already shows, by measure, grain and filter.
type Shown struct {
	Measure string  `json:"measure"`
	Grain   string  `json:"grain"`
	Filter  string  `json:"filter,omitempty"`
	Value   float64 `json:"value"`
	Text    string  `json:"text,omitempty"`
}

// Inputs is what code gathered for one dataset version before the brief is cut. Finder outputs here passed their
// judge; keys and profile rows never reach Inputs.
type Inputs struct {
	Family  string
	Dataset string
	Version int
	Meaning string
	Roles   map[string]string
	Outside []string
	Scope   *askceap.Scope
	Cells   []Cell
	Groups  []Group
	Flags   []Flags
	Changes []Change
	Entries []string
	Shown   []Shown
	Curated []CuratedAnswer
}

// CuratedAnswer is one answer CEAP computes that a curated check may name, with what its number is.
type CuratedAnswer struct {
	Name  string `json:"name"`
	Reads string `json:"reads"`
}

// Brief is what the analyst reads: only month and year cells before the cut, judged finder outputs as of the cut,
// group centres of at least MinGroupSize members, flag counts, the knowledge entries and the numbers already shown.
type Brief struct {
	Dataset string            `json:"dataset"`
	Version int               `json:"version"`
	Cut     string            `json:"cut,omitempty"`
	Meaning string            `json:"meaning,omitempty"`
	Roles   map[string]string `json:"roles,omitempty"`
	Outside []string          `json:"outside,omitempty"`
	Tables  []BriefTable      `json:"tables"`
	Cells   []Cell            `json:"cells,omitempty"`
	Groups  []Group           `json:"groups,omitempty"`
	Flags   []Flags           `json:"flags,omitempty"`
	Changes []Change          `json:"changes,omitempty"`
	Entries []string          `json:"entries,omitempty"`
	Shown   []Shown           `json:"alreadyShown,omitempty"`
	Curated []CuratedAnswer   `json:"curated,omitempty"`
}

// BriefGrain is one cube grain and the columns it keeps; "year" is read from its month or day.
type BriefGrain struct {
	Name string   `json:"name"`
	Keys []string `json:"keys"`
}

// BriefTable is one table a plan may read, with its grains and the columns that are not hidden.
type BriefTable struct {
	Name     string           `json:"name"`
	Cube     bool             `json:"cube"`
	Grains   []BriefGrain     `json:"grains,omitempty"`
	Measures []string         `json:"measures,omitempty"`
	Columns  []askceap.Column `json:"columns"`
}

// Build cuts the inputs into the brief: cells before the cut with at least cube.MinCellRows rows, changes before the
// cut, groups of at least MinGroupSize members. It trims the oldest cells, then the entries, then column values until
// the brief fits MaxBriefTokens.
func Build(in *Inputs) Brief {
	cut := Cut(in.Cells)
	b := Brief{Dataset: in.Dataset, Version: in.Version, Cut: cut, Meaning: in.Meaning, Roles: in.Roles, Outside: in.Outside,
		Tables: briefTables(in.Scope), Entries: in.Entries, Shown: in.Shown, Flags: in.Flags, Curated: in.Curated}
	for _, c := range in.Cells {
		if c.Rows >= cube.MinCellRows && before(c, cut) {
			b.Cells = append(b.Cells, c)
		}
	}
	for _, g := range in.Groups {
		if g.Size >= MinGroupSize {
			b.Groups = append(b.Groups, g)
		}
	}
	for _, c := range in.Changes {
		if cut == "" || c.At < cut {
			b.Changes = append(b.Changes, c)
		}
	}
	b.fit()
	return b
}

// Cut is the start of the month where the last 25% of rows begin, the time T: the brief holds what came before, and
// checks read after it or at a finer grain. It is empty when the data has fewer than 4 months.
func Cut(cells []Cell) string {
	var months []Cell
	var total int64
	for _, c := range cells {
		if c.Grain == GrainMonth {
			months, total = append(months, c), total+c.Rows
		}
	}
	if len(months) < 4 {
		return ""
	}
	slices.SortFunc(months, func(a, b Cell) int { return cmp.Compare(a.At, b.At) })
	var tail int64
	for i := len(months) - 1; i > 0; i-- {
		if tail += months[i].Rows; tail*4 >= total {
			return months[i].At + "-01"
		}
	}
	return months[1].At + "-01"
}

// before says whether a cell ends before the cut: a month before it, or a whole year before it.
func before(c Cell, cut string) bool {
	if cut == "" {
		return true
	}
	if c.Grain == GrainYear {
		return c.At+"-12-31" < cut
	}
	return c.Grain == GrainMonth && c.At+"-01" < cut
}

func briefTables(s *askceap.Scope) []BriefTable {
	if s == nil {
		return nil
	}
	out := make([]BriefTable, 0, len(s.Tables))
	for i := range s.Tables {
		t := &s.Tables[i]
		bt := BriefTable{Name: t.Name, Cube: t.Cube, Measures: measureForms(t)}
		if t.Cube {
			bt.Grains = seriesGrains(t.Shape)
		}
		for _, c := range t.Columns {
			if !c.Hidden && !strings.HasSuffix(c.Name, "__h") {
				bt.Columns = append(bt.Columns, c)
			}
		}
		out = append(out, bt)
	}
	return out
}

// seriesGrains are the grains a check can read as a series: those with a month or day key, or every grain when the
// shape keeps no time.
func seriesGrains(shape string) []BriefGrain {
	var all, timed []BriefGrain
	for _, g := range askceap.GrainsOf(shape) {
		bg := BriefGrain{Name: g.Name, Keys: g.Keys}
		all = append(all, bg)
		if seriesKey(g) != "" && !g.ByKind {
			timed = append(timed, bg)
		}
	}
	if len(timed) == 0 {
		return all
	}
	return timed
}

// measureForms are the measure strings a plan may name on the table, in the spec 47 plan's own forms.
func measureForms(t *askceap.Table) []string {
	if !t.Cube {
		return []string{"count", "sum", "avg", "min", "max"}
	}
	out := []string{"rows", "clean_rows"}
	out = append(out, t.Counts...)
	for _, m := range t.Measures {
		out = append(out, "sum:"+m, "mean:"+m)
	}
	for _, c := range t.Counts {
		out = append(out, "share:"+c+"/rows")
	}
	return out
}

// Tokens estimates the brief's size in model tokens, at 4 characters a token.
func (b *Brief) Tokens() int {
	body, _ := json.Marshal(b)
	return len(body) / charsPerToken
}

func (b *Brief) fit() {
	slices.SortStableFunc(b.Cells, func(x, y Cell) int { return cmp.Compare(x.At, y.At) })
	for b.Tokens() > MaxBriefTokens && len(b.Cells) > 0 {
		b.Cells = b.Cells[1:]
	}
	for b.Tokens() > MaxBriefTokens && len(b.Entries) > 0 {
		b.Entries = b.Entries[:len(b.Entries)-1]
	}
	for i := range b.Tables {
		for j := range b.Tables[i].Columns {
			if b.Tokens() > MaxBriefTokens {
				b.Tables[i].Columns[j].Values = nil
			}
		}
	}
}
