package business

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func amountCol(name string) dataset.ColumnProfile {
	c := col(name, "double", 500, 1000)
	c.Mean = ptr(12.5)
	return c
}

func TestRFMProbeNeedsPersonTimeAndAmount(t *testing.T) {
	customer := amountCol("Customer ID")
	pay := Table{Dataset: "pay", Version: 4, Time: "step", Columns: []dataset.ColumnProfile{
		col("nameOrig", "string", 900, 1000), amountCol("amount"), amountCol("step")}}
	retail := Table{Dataset: "retail", Version: 1, Columns: []dataset.ColumnProfile{customer, timeCol("InvoiceDate"), amountCol("Price")}}
	if got := RFMProbes(Group{Tables: []Table{retail}}); len(got) != 1 || !strings.Contains(got[0].SQL, `"Customer ID" p`) {
		t.Fatalf("a numeric customer id is a person: %+v", got)
	}
	probes := RFMProbes(Group{Tables: []Table{pay, {Dataset: "plain", Columns: []dataset.ColumnProfile{col("x", "string", 3, 3)}}}})
	if len(probes) != 1 {
		t.Fatalf("probes = %d", len(probes))
	}
	sql := probes[0].SQL
	for _, want := range []string{`"nameOrig" p`, `max(CAST("step" AS double))`, `try_cast("amount" AS double)`, "WHERE _dataset_version = 4", "ntile(5)"} {
		if !strings.Contains(sql, want) {
			t.Errorf("sql misses %q: %s", want, sql)
		}
	}
	orders := Table{Dataset: "orders", Version: 1, Columns: []dataset.ColumnProfile{col("customer_id", "string", 900, 1000), timeCol("bought_at"), amountCol("total_value")}}
	if got := RFMProbes(Group{Tables: []Table{orders}}); len(got) != 1 || !strings.Contains(got[0].SQL, `to_unixtime(try_cast("bought_at" AS timestamp))`) {
		t.Fatalf("orders probe %+v", got)
	}
}

func TestRFMFactsCountEverySegment(t *testing.T) {
	p := RFMProbes(Group{Tables: []Table{{Dataset: "pay", Version: 1, Columns: []dataset.ColumnProfile{
		col("customer_id", "string", 900, 1000), timeCol("at"), amountCol("amount")}}}})[0]
	facts := p.Facts([][]string{{"dormant", "60", "40"}, {"champions", "30", "40"}, {"others", "20", "40"}, {"new", "x", "40"}, {"short"}})
	if len(facts) != 1 || facts[0].Kind != "segment" || facts[0].Support != 110 || len(facts[0].Chart) != 5 {
		t.Fatalf("facts %+v", facts)
	}
	if !strings.Contains(facts[0].Finding, "30 champions") || !strings.Contains(facts[0].Finding, "(20 in no segment)") {
		t.Fatalf("finding %s", facts[0].Finding)
	}
	if got := p.Facts([][]string{{"dormant", "60", "40"}}); got != nil {
		t.Fatalf("under the floor: %+v", got)
	}
	if got := p.Facts([][]string{{"dormant", "600", "3"}}); got != nil {
		t.Fatalf("nobody comes back, yet segments: %+v", got)
	}
	if n := PlanNext(&facts[0], true); n.Template != "customer-value" {
		t.Fatalf("next %+v", n)
	}
}
