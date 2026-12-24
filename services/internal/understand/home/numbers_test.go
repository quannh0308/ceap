package home

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

// Only stray dates set apart by a gap are outside the range; thin real edge days stay in it.
func TestTheDateRangeTrimsTheEdgesAndCountsTheRowsOutside(t *testing.T) {
	thin := []dataset.DayCount{{Day: "2011-01-01", Count: 2}, {Day: "2011-01-02", Count: 500}, {Day: "2011-01-03", Count: 497}, {Day: "2011-01-04", Count: 1}}
	if from, to, outside := trimDays(thin, 1000); from != "2011-01-01" || to != "2011-01-04" || outside != 0 {
		t.Fatalf("thin edges were cut: %s %s %d", from, to, outside)
	}
	days := []dataset.DayCount{{Day: "2001-01-01", Count: 1}, {Day: "2011-01-01", Count: 600}, {Day: "2016-12-31", Count: 398}, {Day: "2088-05-01", Count: 1}}
	from, to, outside := trimDays(days, 1_000_000)
	if from != "2011-01-01" || to != "2016-12-31" || outside != 2000 {
		t.Fatalf("%s %s %d", from, to, outside)
	}
	x := copyFacts(t, "olist")
	if got := describeOf(x.Family); got != "An online store: 443,707 rows in 5 tables, Sep 2016 to Oct 2018. Most are order lines (112,650). About 4 rows dated outside this range are left out." {
		t.Fatal(got)
	}
}
