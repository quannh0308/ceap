package home

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func TestTheDateRangeTrimsTheEdgesAndCountsTheRowsOutside(t *testing.T) {
	days := []dataset.DayCount{{Day: "2001-01-01", Count: 1}, {Day: "2011-01-01", Count: 600}, {Day: "2016-12-31", Count: 398}, {Day: "2088-05-01", Count: 1}}
	from, to, outside := trimDays(days, 1_000_000)
	if from != "2011-01-01" || to != "2016-12-31" || outside != 2000 {
		t.Fatalf("%s %s %d", from, to, outside)
	}
	x := copyFacts(t, "olist")
	if got := describeOf(x.Family); got != "An online store: 443,707 rows in 5 tables, Oct 2016 to Aug 2018. Most are order lines (112,650 in olist_order_items). About 430 rows are dated outside this range and left out of it." {
		t.Fatal(got)
	}
}
