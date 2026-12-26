package modelrecipe

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/brain"
)

func labelRecipe(table string, key ...string) Recipe {
	return FromBrainSpec(brain.Spec{Name: "label-" + table + "-flag", Dataset: "fam", Entity: brain.SpecEntity{Table: table, Key: key, Time: "at"},
		Label: brain.SpecLabel{Kind: brain.KindColumn, Table: table}})
}

func TestAKeyThatNamesNoEntityPicksItsTablesOwnRows(t *testing.T) {
	for _, c := range []struct {
		table string
		key   []string
		want  string
	}{
		{"card_history", []string{"row_id"}, UnitRow},
		{"parcel_shipments", []string{"shipment_id"}, UnitRow},
		{"greenhouse_sensors", []string{"reading_id"}, UnitRow},
		{"retail_catalog", []string{"StockCode"}, UnitRow},
		{"online_retail", []string{"Customer ID"}, UnitCustomer},
		{"taxi_trips", []string{"trip_id"}, UnitTrip},
		{"paysim", []string{"nameOrig"}, UnitAccount},
		{"telco", []string{"customerID"}, UnitCustomer},
	} {
		r := labelRecipe(c.table, c.key...)
		if r.Unit.Kind != c.want {
			t.Errorf("%s %v: unit %s, want %s", c.table, c.key, r.Unit.Kind, c.want)
		}
		if c.want == UnitRow && (r.IsPersonUnit() || !r.NamesPeople() || UnitPlural(r.Unit.Kind) != "rows") {
			t.Errorf("%s: a row unit is no person, may name people and counts rows", c.table)
		}
	}
	if got := dataWords(labelRecipe("parcel_shipments", "shipment_id")); got != "It reads parcel_shipments and picks from its own rows." {
		t.Errorf("data words: %q", got)
	}
}

func TestACustomOutcomeKeyNamesItsOwnUnit(t *testing.T) {
	p := brain.Plan{Dataset: "fam"}
	o := brain.Outcome{Name: "late", Custom: &brain.Custom{Table: "parcel_shipments", Key: "shipment_id"}}
	if kind, _ := planUnit(p, o); kind != UnitRow {
		t.Errorf("custom key shipment_id: %s", kind)
	}
}

func TestUnitMismatchFlagsPeopleWordsOnAKeyThatNamesNoPerson(t *testing.T) {
	stored := labelRecipe("card_history", "row_id")
	stored.Unit.Kind = UnitCustomer
	words := UnitMismatch(stored, map[string][]string{UnitCustomer: {"cc_owner"}})
	if !strings.Contains(words, "customers") || !strings.Contains(words, "row_id names no customer") || !strings.Contains(words, "rows of card_history") {
		t.Errorf("stored customer kind on row_id: %q", words)
	}
	other := labelRecipe("parcel_shipments", "order_ref")
	other.Unit.Kind = UnitCustomer
	if w := UnitMismatch(other, nil); !strings.Contains(w, "names orders") {
		t.Errorf("a key that names another entity: %q", w)
	}
	for _, r := range []Recipe{labelRecipe("card_history", "row_id"), labelRecipe("online_retail", "Customer ID"), finderRecipe(PurposeChanges)} {
		if w := UnitMismatch(r, nil); w != "" {
			t.Errorf("%s reads right but got %q", r.Table, w)
		}
	}
	read := labelRecipe("shop", "cust_no")
	read.Unit.Kind = UnitCustomer
	if w := UnitMismatch(read, map[string][]string{UnitCustomer: {"cust_no"}}); w != "" {
		t.Errorf("the family's reading gives cust_no to customers: %q", w)
	}
}

func TestTrainedVersionReadsTheDataBlocksRecord(t *testing.T) {
	run := Run{Blocks: map[string]BlockState{BlockData: {Ran: &Ran{Facts: map[string]string{"newModel": "3"}}}}}
	if empty := (&Run{}); run.TrainedVersion() != 3 || empty.TrainedVersion() != 0 {
		t.Fatal(run.TrainedVersion())
	}
}
