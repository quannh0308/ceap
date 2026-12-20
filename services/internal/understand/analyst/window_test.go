package analyst

import (
	"fmt"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

func TestAClaimAfterTheCutReadsFromTheCutEvenWithAPlaceFilter(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	whole := askceap.Plan{Table: taxiCube, Grain: "place_day", Measures: []askceap.Measure{{Name: "rides", Measure: "rows"}}, Groups: []string{"month"},
		Filters: []askceap.Filter{eq("place", "237")}, Limit: 10}
	cut := whole
	cut.Filters = []askceap.Filter{eq("place", "237"), from("month", "2015-07")}
	r.series(t, k.Scope, cut, []string{"2015-07", "1000", "1000"}, []string{"2016-06", "800", "800"})
	got := checkOne(t, k, planIdea("Rides in zone 237 fall after the cut date.", ExpectDown, whole))
	if got.Claim != "Rides in zone 237 fall after 2015-07." || got.Verdict != VerdictHeld || !strings.Contains(got.Text, "from 1,000 for 2015-07 to 800 for 2016-06") {
		t.Fatalf("want the plan read from the cut, got %+v", got)
	}
}

func TestAMonthSeriesOfWholeYearsComparesTheFirstAndLastYear(t *testing.T) {
	var rows [][]string
	for i := range 36 {
		n := 100 + 10*i
		rows = append(rows, []string{fmt.Sprintf("%d-%02d", 1993+i/12, i%12+1), fmt.Sprint(n), fmt.Sprint(n)})
	}
	rows = append([][]string{{"1992-12", "5", "5"}}, rows...)
	first, last, ok := fullYears(rows, false, false)
	if !ok || first[0] != "the 1993 monthly average" || first[1] != "155" || first[2] != "1860" || last[0] != "the 1995 monthly average" || last[1] != "395" {
		t.Fatalf("first %v last %v %v", first, last, ok)
	}
	if _, _, ok := fullYears(rows[:20], false, false); ok {
		t.Fatal("fewer than two whole years keep the first and the last month")
	}
}
