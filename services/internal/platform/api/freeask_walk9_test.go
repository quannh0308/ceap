package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestOnlyATableWithNoPersonDropsTheFloor(t *testing.T) {
	weather := business.Table{Dataset: "weather_central_park", Version: 2, Time: "date",
		Columns: []dataset.ColumnProfile{{Name: "id", Type: "string"}, {Name: "date", Type: "bigint"}, {Name: "element", Type: "string"}}}
	paysim := business.Table{Dataset: "paysim_full", Version: 2,
		Columns: []dataset.ColumnProfile{{Name: "type", Type: "string"}, {Name: "is_flagged_fraud", Type: "bigint"}, {Name: "bank_id", Type: "bigint"}, {Name: "ref", Type: "string", Masked: true}}}
	telco := business.Table{Dataset: "ibm_telco_churn", Version: 2, Columns: []dataset.ColumnProfile{{Name: "customer_id", Type: "string"}, {Name: "churn", Type: "boolean"}}}
	if got := baseTable(home.Family{}, &weather); !got.PeopleFree || got.MainTime != "date" {
		t.Fatalf("weather: %+v", got)
	}
	for _, tbl := range []business.Table{paysim, telco} {
		if got := baseTable(home.Family{}, &tbl); got.PeopleFree {
			t.Fatalf("%s holds people but dropped the floor", tbl.Dataset)
		}
	}
}

func TestAChargeEachMonthIsNotInMonths(t *testing.T) {
	tbl := business.Table{Notes: &business.Notes{Meaning: map[string]string{"monthly_charges": "The monthly charges for the customer.",
		"fee": "The amount charged each month.", "tenure": "The number of months the customer has stayed.", "fare": "The fare in dollars."}}}
	for col, want := range map[string]string{"monthly_charges": "", "fee": "", "tenure": "months", "fare": "dollars"} {
		if got := unitOf(&tbl, col); got != want {
			t.Errorf("%s: %q, want %q", col, got, want)
		}
	}
}
