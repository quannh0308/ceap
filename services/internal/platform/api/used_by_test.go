package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestALenderSaysWhoReadsIt(t *testing.T) {
	u := weatherUse{family: "TLC yellow", days: 10, what: "25 mm of snow or more", rides: -15, speed: -3.6}
	if got := u.statement().Text; got != "TLC yellow reads this daily weather: on its 10 weekdays with 25 mm of snow or more, rides were -15.0% and trip speed -3.6% against dry weekdays of the same month." {
		t.Fatalf("weather %q", got)
	}
	f := home.Family{Members: []home.Member{{Table: business.Table{Dataset: "tlc_zones", Rows: 265, Columns: []dataset.ColumnProfile{{Name: "borough", DistinctCount: 7}}}}}}
	got := (&Server{}).zonesStatement(f, "tlc_zones", []string{"TLC yellow", "NYC yellow", "TLC slice", "FHV trips"}).Text
	if got != "A lookup of 265 zones in 7 boroughs, not data to learn from: CEAP names the pickup zones of 4 taxi families with it (FHV trips, NYC yellow, TLC slice and 1 more)." {
		t.Fatalf("zones %q", got)
	}
}
