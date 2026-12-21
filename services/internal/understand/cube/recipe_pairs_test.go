package cube

import (
	"fmt"
	"strings"
	"testing"
)

func weeklyRows(w weekly) [][]string {
	var rows [][]string
	for z, weeks := range w.zones {
		for wk, zw := range weeks {
			rows = append(rows, []string{wk + " 00:00:00.000", z, fmt.Sprint(zw.rides * 5), fmt.Sprint(zw.dist * 5), fmt.Sprint(zw.dur * 5), "5"})
		}
	}
	return rows
}

func TestRecipePairsMatchTheLiveWeeksWithTheRecipeSeedAndStayFixed(t *testing.T) {
	w := syntheticWeeks(30, 24, 2, 3)
	rows := weeklyRows(w)
	touching := [][2]string{{"30", "29"}}
	pairs, from, to := RecipePairs(rows, 263, nil, touching, "busy-zones/1")
	if len(pairs) != 15 || from != w.weeks[4] || to != addDays(w.weeks[23], 6) {
		t.Fatalf("%d pairs over %s to %s", len(pairs), from, to)
	}
	same := MatchPairs(readWeekly(rows, 263), w.weeks[4:], touchSet(touching), "busy-zones/1", GuidanceZones)
	again, _, _ := RecipePairs(rows, 263, nil, touching, "busy-zones/1")
	other, _, _ := RecipePairs(rows, 263, nil, touching, "busy-zones/2")
	moved := 0
	for i := range pairs {
		if pairs[i] != same[i] || pairs[i] != again[i] {
			t.Fatalf("pair %d moved: %+v %+v %+v", i, pairs[i], same[i], again[i])
		}
		if pairs[i].Treated != other[i].Treated {
			moved++
		}
	}
	if moved == 0 {
		t.Fatal("another recipe version drew the same coin for every pair")
	}
	holiday := []Holiday{{Day: addDays(w.weeks[22], 2), Name: "a holiday"}}
	_, from, _ = RecipePairs(rows, 263, holiday, touching, "busy-zones/1")
	if from != w.weeks[3] {
		t.Fatalf("a holiday week did not move the window back: %s", from)
	}
	if p, _, _ := RecipePairs(rows[:10], 263, nil, nil, "x"); p != nil {
		t.Fatal("too few weeks still made pairs")
	}
	if !strings.Contains(RecipePairsSQL(Plan{Dataset: "nyc_yellow", Version: 2, Distance: "trip_distance"}, "2016-12-31"), "BETWEEN '2016-07-30' AND '2016-12-31'") {
		t.Fatal(RecipePairsSQL(Plan{Dataset: "nyc_yellow", Version: 2, Distance: "trip_distance"}, "2016-12-31"))
	}
}
