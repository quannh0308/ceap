package analyst

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

func TestAMonthSeriesWithOneMonthIsReadAgainByDay(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	p := askceap.Plan{Table: taxiCube, Grain: "base", Measures: []askceap.Measure{{Name: "rides", Measure: "rows"}}, Groups: []string{"month"},
		Filters: []askceap.Filter{eq("day_type", "weekday")}, Limit: 10}
	byDay := k.timeSeriesBy(p, []string{"day"})
	c, err := askceap.Check(k.Scope, byDay)
	if err != nil {
		t.Fatalf("check: %v", err)
	}
	daySQL := askceap.Render(&c).SQL
	r.exact[daySQL] = [][]string{{"2015-07-01", "1000", "1000"}, {"2015-07-31", "2000", "2000"}}
	r.on([][]string{{"2015-07", "1000", "1000"}}, taxiCube)
	res := checkOne(t, k, planIdea("Weekday rides rose.", ExpectUp, p))
	if res.Verdict == VerdictCannotCheck && strings.Contains(res.Reason, "fewer than 2 time groups") {
		t.Fatalf("a one-month series was not read by day: %+v", res)
	}
	if len(r.started) != 2 || r.started[1].SQL != daySQL {
		t.Fatalf("want the month read, then the day read: %d reads", len(r.started))
	}
}
