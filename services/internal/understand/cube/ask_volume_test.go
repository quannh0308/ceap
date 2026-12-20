package cube

import (
	"strings"
	"testing"
)

func cellOf(keys []string, n map[string]float64) Cell { return Cell{Key: keys, N: n} }

func TestATransactionTableWithNoOutcomeAsksByBandAndByMonth(t *testing.T) {
	g := grammar{p: Plan{Shape: ShapeTransaction, Type: "type", Amount: "amount", Time: "date"}, rows: 1_056_320}
	bands := Cells{Rows: []Cell{
		cellOf([]string{"1000.00 to 10000.00"}, map[string]float64{"rows": 500_000, "s_amount": 2_000_000_000}),
		cellOf([]string{"10000.00 to 100000.00"}, map[string]float64{"rows": 90_000, "s_amount": 3_000_000_000}),
		cellOf([]string{"0.00 to 100.00"}, map[string]float64{"rows": 200_000, "s_amount": 6_000_000}),
	}}
	band, ok := g.moneyByBand(bands)
	if !ok || band.a.Where != "amount band 10,000 to 100,000, 59.9% of amount" || !strings.Contains(band.a.Text, "0 to 100 0.1% of the amount") || Grounded(band.a.Text, band.a.Numbers) != nil {
		t.Fatalf("band %+v", band.a)
	}
	months := Cells{Rows: []Cell{
		cellOf([]string{"1998-12"}, map[string]float64{"rows": 40_000, "s_amount": 300_000_000}),
		cellOf([]string{"1993-01"}, map[string]float64{"rows": 1_500, "s_amount": 2_000_000}),
	}}
	busy, ok := g.busiestTime(months, "month")
	if !ok || !strings.Contains(busy.a.Text, "the busiest is 1998-12 with 40,000 rows and the quietest 1993-01 with 1,500 rows") || Grounded(busy.a.Text, busy.a.Numbers) != nil {
		t.Fatalf("busy %+v %v", busy.a, Grounded(busy.a.Text, busy.a.Numbers))
	}
}

func TestALogAsksWhereItsRarestLevelGathers(t *testing.T) {
	g := grammar{p: Plan{Shape: ShapeLog, Level: "level", Template: "template_id"}}
	levels := Cells{Rows: []Cell{cellOf([]string{"INFO"}, map[string]float64{"rows": 9000}), cellOf([]string{"WARN"}, map[string]float64{"rows": 1200})}}
	if rarestLevel(levels) != "WARN" {
		t.Fatalf("rarest %q", rarestLevel(levels))
	}
	hours := Cells{Rows: []Cell{
		cellOf([]string{"3", "INFO"}, map[string]float64{"rows": 4000}), cellOf([]string{"3", "WARN"}, map[string]float64{"rows": 1000}),
		cellOf([]string{"14", "INFO"}, map[string]float64{"rows": 5000}), cellOf([]string{"14", "WARN"}, map[string]float64{"rows": 200}),
	}}
	f, ok := g.levelShare(hours, "WARN", "hour")
	if !ok || f.q.ID != "level_hour" || f.lever != ActFix || !strings.Contains(f.a.Text, "WARN lines are most common at 3:00: 1,000 of its 5,000 lines (20.0%)") ||
		Grounded(f.a.Text, f.a.Numbers) != nil {
		t.Fatalf("hour %+v %v", f.a, Grounded(f.a.Text, f.a.Numbers))
	}
}

func TestABandTooSmallToShowStillCountsInTheTotal(t *testing.T) {
	g := grammar{p: Plan{Shape: ShapeTransaction, Amount: "price", Time: "date"}, rows: 112_650}
	bands := Cells{Rows: []Cell{
		cellOf([]string{"100.00 to 1000.00"}, map[string]float64{"rows": 39_639, "s_amount": 8_548_617}),
		cellOf([]string{"10.00 to 100.00"}, map[string]float64{"rows": 70_977, "s_amount": 3_683_996}),
		cellOf([]string{"1000.00 to 10000.00"}, map[string]float64{"rows": 846, "s_amount": 1_343_114}),
	}}
	band, ok := g.moneyByBand(bands)
	if !ok || band.a.Where != "price band 100 to 1,000, 63.0% of price" {
		t.Fatalf("band %+v", band.a)
	}
}

func TestASnapshotWithNoTenureAsksForNoTenureBand(t *testing.T) {
	g := grammar{p: Plan{Shape: ShapeSnapshot, Outcome: "churned"}, rows: 5000}
	pairs := Cells{Rows: []Cell{cellOf([]string{"plan", "P99", ""}, map[string]float64{"rows": 400, "outcome": 140})}}
	if _, ok := g.snapshotPair(pairs, "plan"); ok {
		t.Fatal("a pair with no tenure band is asked")
	}
}
