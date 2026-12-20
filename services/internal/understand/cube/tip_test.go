package cube

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func TestEveryTaxiTableGetsTheSameTipOutcome(t *testing.T) {
	tbl := business.Table{Columns: []dataset.ColumnProfile{{Name: "payment_type", Type: "bigint"}, {Name: "total_amount"}}}
	p := Plan{Dataset: "tlc_slice", Shape: ShapeTrip, Amount: "fare_amount", Card: "payment_type", CardValue: "1", Place: "pu_location_id",
		Measures: []string{"trip_distance", "fare_amount", "tip_amount"}}
	got, ok := FindTipSpec(p, tbl)
	if !ok || got.Condition != "tip_amount >= 0.2 * fare_amount" || got.Population != "payment_type = 1" || len(got.Leakage) != 2 || got.Rule != "pu_location_id" {
		t.Fatalf("tip = %+v %v", got, ok)
	}
	if _, ok := FindTipSpec(Plan{Shape: ShapeLog}, tbl); ok {
		t.Fatal("a log has no tip outcome")
	}
}
