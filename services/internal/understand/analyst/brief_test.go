package analyst

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

func months(from, n int, rows int64) []Cell {
	var out []Cell
	for i := range n {
		y, m := from+i/12, i%12+1
		out = append(out, Cell{Grain: GrainMonth, At: fmt.Sprintf("%d-%02d", y, m), Rows: rows, Values: map[string]float64{"fare_amount": float64(rows) * 12}})
	}
	return out
}

func TestCutIsWhereTheLastQuarterOfRowsBegins(t *testing.T) {
	if got := Cut(months(2013, 48, 1000)); got != "2016-01-01" {
		t.Fatalf("48 even months cut at month 37, got %q", got)
	}
	cells := append(months(2014, 24, 100), months(2016, 12, 1000)...)
	if got := Cut(cells); got != "2016-09-01" {
		t.Fatalf("a busy last year moves the cut late, got %q", got)
	}
	if got := Cut(months(2016, 3, 1000)); got != "" {
		t.Fatalf("under 4 months has no cut, got %q", got)
	}
	if got := Cut([]Cell{{Grain: GrainMonth, At: "2016-01", Rows: 1}, {Grain: GrainMonth, At: "2016-02", Rows: 1}, {Grain: GrainMonth, At: "2016-03", Rows: 1}, {Grain: GrainMonth, At: "2016-04", Rows: 100}}); got != "2016-04-01" {
		t.Fatalf("one huge last month is the cut, got %q", got)
	}
}

func TestBriefHoldsNoKeyNoProfileAndNothingAfterTheCut(t *testing.T) {
	cells := append(months(2013, 48, 1000), Cell{Grain: GrainMonth, At: "2012-12", Rows: 19}, Cell{Grain: GrainYear, At: "2014", Rows: 12000}, Cell{Grain: GrainYear, At: "2016", Rows: 12000})
	in := &Inputs{Dataset: "nyc_yellow", Version: 2, Scope: taxiScope(), Cells: cells,
		Groups:  []Group{{EntityKind: "card", ID: 0, Size: 40, Centre: map[string]float64{"night_share": 0.6}}, {EntityKind: "card", ID: 1, Size: 3, Centre: map[string]float64{"night_share": 0.9}}},
		Flags:   []Flags{{EntityKind: "card", Flagged: 6, Eligible: 6139}},
		Changes: []Change{{Measure: "rides", Grain: "month", At: "2015-09-01", Before: 100, After: 80}, {Measure: "rides", Grain: "month", At: "2016-06-01", Before: 90, After: 70}},
		Entries: []string{"Rides by zone."}, Shown: []Shown{{Measure: "rows", Grain: "month", Value: 12000}}}
	b := Build(in)
	body, _ := json.Marshal(b)
	text := string(body)
	for _, banned := range []string{"rider_email", "medallion__h", "card-", "entity_key", `"at":"2016-`, "2012-12", `"at":"2016"`, `"id":1`, "labelShare"} {
		if strings.Contains(text, banned) {
			t.Fatalf("the brief holds %q: %s", banned, text)
		}
	}
	if b.Cut != "2015-12-01" || len(b.Cells) != 36 || len(b.Groups) != 1 || len(b.Changes) != 1 || len(b.Flags) != 1 || len(b.Tables) != 2 {
		t.Fatalf("unexpected brief: cut %s, %d cells, %d groups, %d changes", b.Cut, len(b.Cells), len(b.Groups), len(b.Changes))
	}
	if !strings.Contains(text, `"grains":[{"name":"base","keys":["month","hour","day_type","place","extra"]},{"name":"month"`) || !strings.Contains(text, "alreadyShown") {
		t.Fatalf("the brief lacks the grains or the shown numbers: %s", text)
	}
}

func TestBriefFitsTheTokenBudget(t *testing.T) {
	s := taxiScope()
	for i := range s.Tables[0].Columns {
		s.Tables[0].Columns[i].Values = make([]string, 3000)
	}
	in := &Inputs{Dataset: "nyc_yellow", Scope: s, Cells: months(1900, 1200, 1000), Entries: []string{strings.Repeat("x", 200000)}}
	b := Build(in)
	if b.Tokens() > MaxBriefTokens || len(b.Entries) != 0 {
		t.Fatalf("want at most %d tokens with the long entry dropped, got %d", MaxBriefTokens, b.Tokens())
	}
	if Build(&Inputs{Dataset: "x"}).Tables != nil {
		t.Fatal("no scope means no tables")
	}
}
