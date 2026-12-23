package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestAWholeNumberColumnMeantAsATimeUnitCountsThatUnit(t *testing.T) {
	tbl := business.Table{Notes: &business.Notes{Meaning: map[string]string{"tick": "One tick is one hour of the run.", "weekday": "The day of the week.",
		"visits": "Visits per day.", "spent": "Days spent in hospital.", "label": "The month of the year."}}}
	for col, want := range map[string]string{"tick": "hours", "weekday": "", "visits": "", "spent": "days", "label": ""} {
		if got := timeUnitOf(&tbl, &dataset.ColumnProfile{Name: col, Type: "bigint"}); got != want {
			t.Errorf("%s: %q, want %q", col, got, want)
		}
	}
	if got := timeUnitOf(&tbl, &dataset.ColumnProfile{Name: "tick", Type: "string"}); got != "" {
		t.Errorf("a text column read a unit: %q", got)
	}
}

func TestAPlaceColumnIsNamedByItsMeaning(t *testing.T) {
	lo, hi := "20230101", "20231231"
	readings := business.Table{Dataset: "river_levels", Version: 1, Time: "day", Notes: &business.Notes{Meaning: map[string]string{"site": "The river gauge identifier."}},
		Columns: []dataset.ColumnProfile{{Name: "site", Type: "string", DistinctCount: 80}, {Name: "day", Type: "bigint", Min: &lo, Max: &hi},
			{Name: "parameter", Type: "string", DistinctCount: 2}, {Name: "value", Type: "bigint"}}}
	if got := baseTable(home.Family{}, &readings); got.Place != "site" || got.PlaceNoun != "gauge" {
		t.Fatalf("%q %q", got.Place, got.PlaceNoun)
	}
	readings.Notes.Meaning["site"] = "Where the reading was taken."
	if got := baseTable(home.Family{}, &readings); got.Place != "site" || got.PlaceNoun != "site" {
		t.Fatalf("%q %q", got.Place, got.PlaceNoun)
	}
}
