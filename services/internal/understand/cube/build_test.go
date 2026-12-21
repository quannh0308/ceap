package cube

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/clean"
)

type fixture struct {
	Dataset string                  `json:"dataset"`
	Version int                     `json:"version"`
	Rows    int64                   `json:"rows"`
	Key     []string                `json:"key"`
	Time    string                  `json:"time"`
	PII     []string                `json:"pii"`
	Columns []dataset.ColumnProfile `json:"columns"`
}

// loadTable reads a dev profile saved on 2026-12-18 as a table.
func loadTable(t *testing.T, id string) business.Table {
	t.Helper()
	raw, err := os.ReadFile("testdata/" + id + ".json")
	if err != nil {
		t.Fatal(err)
	}
	var f fixture
	if err := json.Unmarshal(raw, &f); err != nil {
		t.Fatal(err)
	}
	return business.Table{Dataset: f.Dataset, Version: f.Version, Rows: f.Rows, Key: f.Key, Time: f.Time, Columns: f.Columns,
		Notes: &business.Notes{PII: f.PII, Personal: map[string]string{}}}
}

func ruleNames(p Plan) []string {
	out := make([]string, 0, len(p.Rules))
	for _, r := range p.Rules {
		out = append(out, r.Name)
	}
	return out
}

func TestEachDevFamilyGetsTheGrainOfItsShape(t *testing.T) {
	want := map[string]string{
		"nyc_yellow": ShapeTrip, "card_history": ShapeTransaction, "fin_trans": ShapeTransaction, "paysim_full": ShapeTransaction,
		"ibm_telco_churn": ShapeSnapshot, "hdfs_1b": ShapeLog, "fin_account": "", "telco_sessions": "",
	}
	for id, shape := range want {
		if got := Shape(loadTable(t, id)); got != shape {
			t.Errorf("%s: shape %q, want %q", id, got, shape)
		}
	}
}

func TestTheTaxiPlanReadsTripsWithTheCleanRules(t *testing.T) {
	p, ok := BuildPlan(loadTable(t, "nyc_yellow"))
	if !ok || p.Time != "tpep_pickup_datetime" || p.End != "tpep_dropoff_datetime" || p.Place != "pu_location_id" {
		t.Fatalf("plan %+v", p)
	}
	if p.Amount != "fare_amount" || p.Distance != "trip_distance" || p.Card != "payment_type" || p.CardValue != "1" || p.CashValue != "2" {
		t.Fatalf("money and payment %+v", p)
	}
	names := ruleNames(p)
	for _, n := range []string{"negative fare amount with no reversal code", "reversal of fare amount", "fare amount over 500",
		"tip amount over 500", "ride over 24 hours", "trip distance over 100 miles", "speed over 80 mph", "fare amount under 2.50"} {
		if !slices.Contains(names, n) {
			t.Errorf("no rule %q in %v", n, names)
		}
	}
	if slices.ContainsFunc(names, func(n string) bool { return n == "negative total amount with no reversal code" }) {
		t.Error("the total is not a per-trip charge the rules read")
	}
	if !slices.Contains(p.ByValue, "vendor_id") || !slices.Contains(p.Empty, "store_and_fwd_flag") || !slices.Contains(p.Empty, "improvement_surcharge") {
		t.Errorf("starts need the vendor rollup and both empty columns: %v %v", p.ByValue, p.Empty)
	}
	if !slices.Contains(p.Positive, "extra") || !slices.Contains(p.Positive, "mta_tax") {
		t.Errorf("the hour surcharge needs extra and the tax counted above zero: %v", p.Positive)
	}
	if len(p.When) != 0 {
		t.Error("a billion-row table counts no empty-when rollup")
	}
}

func TestATaxiReversalNeedsItsCode(t *testing.T) {
	p, _ := BuildPlan(loadTable(t, "nyc_yellow"))
	i := slices.IndexFunc(p.Rules, func(r clean.Rule) bool { return r.Name == "reversal of fare amount" })
	got := p.Rules[i].SQL(p.Derived())
	if got != `CAST("fare_amount" AS double) < 0 AND CAST("payment_type" AS varchar) IN ('3', '4')` {
		t.Fatal(got)
	}
	keep := clean.Keep(p.Rules[:1], p.Derived())
	if keep != `NOT (coalesce(CAST(date_diff('second', "tpep_pickup_datetime", "tpep_dropoff_datetime") AS double) < 0, false))` {
		t.Fatal(keep)
	}
}

func TestNoKeyOrPersonalColumnIsADimension(t *testing.T) {
	for _, id := range []string{"card_history", "fin_trans", "ibm_telco_churn", "paysim_full"} {
		tb := loadTable(t, id)
		p, ok := BuildPlan(tb)
		if !ok {
			t.Fatalf("%s has no plan", id)
		}
		dims := append(append(append([]string{p.Place, p.Type}, p.ByValue...), p.Segments...), p.When...)
		for _, d := range dims {
			c, _ := tb.Column(d)
			if d != "" && hidden(tb, c) {
				t.Errorf("%s: %s is a dimension", id, d)
			}
			if slices.Contains([]string{"user", "card", "merchant_id", "account_id", "name_orig", "name_dest", "customer_id", "pk"}, d) {
				t.Errorf("%s: key or personal %s is a dimension", id, d)
			}
		}
	}
}

func TestEachShapePlansItsOwnKeys(t *testing.T) {
	pay, _ := BuildPlan(loadTable(t, "paysim_full"))
	if pay.Time != "step" || pay.TimeKind != TimeIndex || pay.Type != "type" || pay.Outcome != "is_fraud" || pay.OutcomeValue != "1" {
		t.Errorf("paysim %+v", pay)
	}
	fin, _ := BuildPlan(loadTable(t, "fin_trans"))
	if fin.TimeKind != TimeCalendar || fin.Amount != "amount" || slices.ContainsFunc(fin.Rules, func(r clean.Rule) bool { return r.Column == "balance" }) {
		t.Errorf("fin keeps a signed balance: %+v", fin)
	}
	telco, _ := BuildPlan(loadTable(t, "ibm_telco_churn"))
	if telco.Tenure != "tenure" || telco.Outcome != "churn" || telco.OutcomeValue != "true" || !slices.Contains(telco.Segments, "contract") {
		t.Errorf("telco %+v", telco)
	}
	if !slices.Contains(telco.When, "tenure") || !slices.Contains(telco.Empty, "total_charges") {
		t.Errorf("telco needs the tenure rollup for its empty total charges: %+v", telco.When)
	}
	logs, _ := BuildPlan(loadTable(t, "hdfs_1b"))
	if logs.Level != "level" || logs.Template != "template_id" || logs.Source != "source" || logs.Partition != LogPartition {
		t.Errorf("logs %+v", logs)
	}
}

func TestARuleOnADerivedColumnNeedsItsInputsInThePlan(t *testing.T) {
	tb := loadTable(t, "nyc_yellow")
	p := Plan{Time: "tpep_pickup_datetime"}
	kept := keepReadable([]clean.Rule{{Name: "ride over 24 hours", Column: clean.Duration}, {Name: "negative fare", Column: "fare_amount"}}, tb, p)
	if len(kept) != 1 || kept[0].Name != "negative fare" {
		t.Fatalf("kept %+v", kept)
	}
	p.End = "tpep_dropoff_datetime"
	if kept := keepReadable([]clean.Rule{{Name: "ride over 24 hours", Column: clean.Duration}}, tb, p); len(kept) != 1 {
		t.Fatal("a duration with a start and an end is readable")
	}
}

func TestACardNegativeAmountIsALikelyRefundNotAnImpossibleValue(t *testing.T) {
	p, _ := BuildPlan(loadTable(t, "card_history"))
	i := slices.IndexFunc(p.Rules, func(r clean.Rule) bool { return r.Column == p.Amount && r.Op == "<" })
	if i < 0 {
		t.Fatalf("no negative amount rule in %v", ruleNames(p))
	}
	if r := p.Rules[i]; r.Kind != clean.KindRefund || r.Name != "negative amount, likely a refund or reversal" {
		t.Fatalf("rule %+v", r)
	}
	if slices.ContainsFunc(p.Rules, func(r clean.Rule) bool { return r.Kind == clean.KindError && r.Column == p.Amount && r.Op == "<" }) {
		t.Error("a card refund is not an impossible value")
	}
}

// FHV trips hold a pickup time and zone but no fare or distance, and their drop-off times sit before the pickups.
// They still get a summary of rides by month, hour and zone, with no speed, fare or duration measure.
func TestForHireTripsWithNoFareGetARideSummary(t *testing.T) {
	fhv := loadTable(t, "fhv_trips")
	if got := Shape(fhv); got != ShapeTrip {
		t.Fatalf("fhv shape %q", got)
	}
	p, ok := BuildPlan(fhv)
	if !ok || p.Time != "pickup_datetime" || p.Place != "p_ulocation_id" || p.End != "" || p.Amount != "" || p.Distance != "" || len(p.Measures) != 0 {
		t.Fatalf("fhv plan %+v", p)
	}
	for _, r := range p.Rules {
		if r.Column == clean.Duration || r.Column == clean.Speed {
			t.Fatalf("a rule reads a duration the plan has no end for: %+v", r)
		}
	}
	if got := Shape(loadTable(t, "telco_sessions")); got != "" {
		t.Fatalf("telco sessions shape %q", got)
	}
}
