package cube

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

func TestAMeasureOverSomePlacesSaysWhichPlacesItCovers(t *testing.T) {
	p := Plan{Place: "id", Type: "element", Dataset: "noaa", Version: 1}
	by := map[string]int64{"TMAX": 13_891, "PRCP": 44_415}
	if got := kindPlaceWords(p, 44_415, by, "TMAX"); got != "across the 13,891 stations that report the daily max temperature" {
		t.Fatalf("TMAX: %q", got)
	}
	if got := kindPlaceWords(p, 44_415, by, "PRCP"); got != "across 44,415 stations" {
		t.Fatalf("PRCP: %q", got)
	}
	one := Plan{Place: "id", PlaceName: "USW00094728"}
	if got := placeWords(one, 1); got != "at station USW00094728" {
		t.Fatalf("one place: %q", got)
	}
}

func TestPlacesAreCountedExactlyFromTheRows(t *testing.T) {
	q := &fakeCube{answers: []answer{{all: []string{"count(DISTINCT \"id\")", "GROUPING SETS"}, rows: []readout.Row{{"TMAX", "13891", "0"}, {"", "44415", "1"}}}}}
	total, by, err := readPlaces(context.Background(), q, Plan{Place: "id", Type: "element", Dataset: "noaa", Version: 2, Places: 44_430})
	if err != nil || total != 44_415 || by["TMAX"] != 13_891 {
		t.Fatalf("total %d by %v err %v", total, by, err)
	}
}
