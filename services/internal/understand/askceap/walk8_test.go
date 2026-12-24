package askceap

import (
	"strings"
	"testing"
)

func walk8Scope() *Scope {
	return &Scope{
		Family: "walk8", Unit: "ops", CubeAt: "2026-12-21T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_tlc_yellow__cube", Dataset: "tlc_yellow", Version: 2, Cube: true, Shape: "trip", Noun: "taxi ride", Time: "tpep_pickup_datetime",
				Measures: []string{"tip_amount"}, Units: map[string]string{"tip_amount": "USD"}, Columns: []Column{{Name: "month", Type: "string"}}},
			{Name: "ds_paysim_full__cube", Dataset: "paysim_full", Version: 2, Cube: true, Shape: "transaction", Noun: "transaction", Time: "step",
				ByValue: []string{"is_flagged_fraud"}, Counts: []string{"outcome"}, Outcome: "fraud",
				Columns: []Column{{Name: "kind", Type: "string", Values: []string{"PAYMENT", "TRANSFER", "is_flagged_fraud"}}, {Name: "band", Type: "string"}}},
			{Name: "ds_paysim_full", Dataset: "paysim_full", Version: 2, Noun: "transaction", Rows: 6362620, Rules: `NOT (coalesce(CAST("amount" AS double) < 0, false))`,
				Columns: []Column{{Name: "amount", Type: "double", Distinct: 5300000}, {Name: "is_flagged_fraud", Type: "bigint", Distinct: 2, Values: []string{"0", "1"}}}},
			{Name: "ds_hdfs__cube", Dataset: "hdfs", Version: 1, Cube: true, Shape: "log", Noun: "log",
				Keys:    map[string]string{"kind": "level", "band": "template_id", "text": "event_type", "extra": "source"},
				Columns: []Column{{Name: "kind", Type: "string", Values: []string{"INFO", "WARN"}}, {Name: "band", Type: "string"}, {Name: "extra", Type: "string"}}},
			{Name: "ds_hdfs", Dataset: "hdfs", Version: 1, Noun: "log", Rows: 11175629,
				Columns: []Column{{Name: "level", Type: "string", Distinct: 2, Values: []string{"INFO", "WARN"}}, {Name: "source", Type: "string", Distinct: 1, Values: []string{"HDFS.log"}},
					{Name: "event_type", Type: "string", Distinct: 35}, {Name: "template_id", Type: "string", Distinct: 35}, {Name: "extra", Type: "string", Distinct: 1}}},
			{Name: "ds_olist_order_items", Dataset: "olist_order_items", Version: 2, Noun: "order line", Rows: 112650,
				Columns: []Column{{Name: "product_id", Type: "string", Hidden: true}, {Name: "product_category_name", Type: "string", Distinct: 73, Words: "product category name"}},
				Links: []Lookup{{Name: "orders", Dataset: "olist_orders", Version: 2, On: "order_id", Key: `"order_id"`, Columns: []Column{{Name: "order_purchase_timestamp", Type: "timestamp", Time: true}}},
					{Name: "products", Dataset: "olist_products", Version: 2, On: "product_id", Key: `"product_id"`, Columns: []Column{{Name: "product_category_name", Type: "string", Distinct: 73}}}}},
			{Name: "ds_olist_products", Dataset: "olist_products", Version: 2, Noun: "product", Rows: 32951,
				Columns: []Column{{Name: "product_category_name", Type: "string", Distinct: 73}}},
		},
	}
}

func checkWalk8(t *testing.T, text string, p Plan) (c Checked, sql string) {
	t.Helper()
	s := walk8Scope()
	c, err := Check(s, FoldLinkedCount(text, s, p))
	if err == nil {
		err = CheckAgainstQuestion(text, s, &c)
	}
	if err != nil {
		t.Fatal(err)
	}
	return c, Render(&c).SQL
}

func TestWalk8ACleanedCubeTotalSaysWhatTheCleanRulesLeaveOut(t *testing.T) {
	c, _ := checkWalk8(t, "What was the total tip amount in January 2015?", Plan{Table: "ds_tlc_yellow__cube", Grain: "month",
		Measures: []Measure{{Name: "total_tip_amount", Measure: "sum:tip_amount"}}, Filters: []Filter{{Column: "month", Op: "=", Value: "2015-01"}}, Limit: 1})
	if kept := Render(&c).Kept; !strings.Contains(kept, "AS left_out") {
		t.Fatalf("a cube total does not count what the clean rules leave out: %q", kept)
	}
	n := Numbers{"total_tip_amount": 19421165.64, LeftOutName: 132860}
	addLiterals(&c, n)
	p := BuildPhrases(&c, n)
	if p["total_tip_amount"] != "19,421,166 USD after the clean rules (132,860 taxi rides left out)" || p["month_2015_01"] != "January 2015" {
		t.Fatalf("%q", p)
	}
	if err := c.checkTimeBeforeNumber("The total tip amount in taxi rides during "+p["total_tip_amount"]+".", p); err == nil {
		t.Fatal("a sentence that puts the total where the month belongs passed")
	}
	if err := c.checkTimeBeforeNumber("The total tip amount in "+p["month_2015_01"]+" was "+p["total_tip_amount"]+".", p); err != nil {
		t.Fatal(err)
	}
}

func TestWalk8RowsOverAnAmountCountRowsNotDistinctAmounts(t *testing.T) {
	plan := Plan{Table: "ds_paysim_full", Measures: []Measure{{Name: "transactions", Measure: "distinct:amount"}},
		Filters: []Filter{{Column: "amount", Op: ">", Value: 1000000.0}}, Limit: 1}
	c, sql := checkWalk8(t, "How many transactions had an amount over 1,000,000?", plan)
	if !strings.Contains(sql, `COUNT(*) AS "transactions"`) || strings.Contains(sql, "DISTINCT") || ReadAs(&c) != "the count of transactions in transaction data, where amount is over 1000000" {
		t.Fatalf("%s %q", sql, ReadAs(&c))
	}
	if _, sql = checkWalk8(t, "How many distinct amounts were over 1,000,000?", plan); !strings.Contains(sql, "DISTINCT") {
		t.Fatalf("a question that asks for distinct values lost them: %s", sql)
	}
}

func TestWalk8OrderLinesByCategoryCountLinesThroughTheirProduct(t *testing.T) {
	c, sql := checkWalk8(t, "Which product category has the most order lines?", Plan{Table: "ds_olist_products", Groups: []string{"product_category_name"},
		Measures: []Measure{{Name: "order_lines", Measure: "count", Column: "product_category_name"}}, Order: []Order{{Column: "order_lines", Desc: true}}, Limit: 1})
	want := `FROM "ds_olist_order_items" c JOIN (SELECT "product_id" AS k, max("product_category_name") AS "product_category_name" FROM "ds_olist_products" WHERE _dataset_version = 2 GROUP BY 1) z2 ON c.product_id = z2.k`
	if !strings.Contains(sql, want) || !strings.Contains(sql, `z2."product_category_name" AS "product_category_name", COUNT(*) AS "order_lines"`) || strings.Contains(sql, "ds_olist_orders") {
		t.Fatal(sql)
	}
	if got := readList(&c); len(got) != 2 || got[1] != "olist_products" {
		t.Fatal(got)
	}
	if _, sql = checkWalk8(t, "Which product category has the most products?", Plan{Table: "ds_olist_products", Groups: []string{"product_category_name"},
		Measures: []Measure{{Name: "products", Measure: "count"}}, Limit: 1}); !strings.Contains(sql, `FROM "ds_olist_products" c WHERE`) {
		t.Fatalf("a count of products moved off the product table: %s", sql)
	}
}

func TestWalk8AFlagColumnNamedAsATypeIsAFilterOnTheColumn(t *testing.T) {
	c, sql := checkWalk8(t, "How many transactions were flagged as fraud by the system?", Plan{Table: "ds_paysim_full__cube", Grain: "type",
		Measures: []Measure{{Name: "flagged_fraud_transactions", Measure: "outcome"}}, Filters: []Filter{{Column: "kind", Op: "=", Value: "is_flagged_fraud"}}, Limit: 1})
	if c.Table.Name != "ds_paysim_full" || !strings.Contains(sql, `COUNT(*) AS "flagged_fraud_transactions"`) || !strings.Contains(sql, `c."is_flagged_fraud" = 1`) {
		t.Fatal(sql)
	}
}

func TestWalk8ALogWordThatIsNoSourceReadsTheTemplate(t *testing.T) {
	cube := Plan{Table: "ds_hdfs__cube", Grain: "base", Measures: []Measure{{Name: "warn_lines", Measure: "rows"}},
		Filters: []Filter{{Column: "extra", Op: "=", Value: "DataNode"}, {Column: "kind", Op: "=", Value: "WARN"}}, Limit: 1}
	base := Plan{Table: "ds_hdfs", Measures: []Measure{{Name: "warn_lines", Measure: "count"}},
		Filters: []Filter{{Column: "source", Op: "=", Value: "DataNode"}, {Column: "level", Op: "=", Value: "WARN"}}, Limit: 1}
	empty := Plan{Table: "ds_hdfs", Measures: []Measure{{Name: "warn_lines", Measure: "count"}},
		Filters: []Filter{{Column: "extra", Op: OpContains, Value: "DataNode"}, {Column: "level", Op: "=", Value: "WARN"}}, Limit: 1}
	byID := Plan{Table: "ds_hdfs", Measures: []Measure{{Name: "warn_lines", Measure: "count"}},
		Filters: []Filter{{Column: "level", Op: "=", Value: "WARN"}, {Column: "template_id", Op: OpContains, Value: "DataNode"}}, Limit: 1}
	byTemplate := Plan{Table: "ds_hdfs__cube", Grain: "template", Measures: []Measure{{Name: "logs", Measure: "rows"}},
		Filters: []Filter{{Column: "band", Op: OpContains, Value: "DataNode"}, {Column: "kind", Op: "=", Value: "WARN"}}, Order: []Order{{Column: "logs", Desc: true}}, Limit: 100}
	for _, p := range []Plan{cube, base, empty, byID, byTemplate} {
		c, sql := checkWalk8(t, "How many WARN lines came from the DataNode source?", p)
		if c.Table.Name != "ds_hdfs" || !strings.Contains(sql, `strpos(CAST(c."event_type" AS varchar), 'DataNode') > 0`) || !strings.Contains(sql, `c."level" = 'WARN'`) {
			t.Fatal(sql)
		}
		if !strings.Contains(ReadAs(&c), "event type holds DataNode") {
			t.Fatal(ReadAs(&c))
		}
	}
	cube.Filters[0].Value = "HDFS.log"
	if c, _ := checkWalk8(t, "How many WARN lines came from the HDFS.log source?", cube); !c.Table.Cube {
		t.Fatal("a real source value moved off the cube")
	}
}

func TestWalk8SnowIsWrittenInMillimetres(t *testing.T) {
	c := Checked{Table: &Table{Columns: []Column{{Name: "element", Type: "string"}, {Name: "data_value", Type: "bigint"}}},
		Plan: Plan{Measures: []Measure{{Name: "total_snowfall", Measure: "sum", Column: "data_value"}}, Filters: []Filter{{Column: "element", Op: "=", Value: "SNOW"}}}}
	if got := c.phraseOf("total_snowfall", 59, Numbers{}); got != "59 mm" {
		t.Fatal(got)
	}
	c.Plan.Filters[0].Value = "PRCP"
	if got := c.phraseOf("total_snowfall", 1234, Numbers{}); got != "123.4 mm (stored as 1,234 tenths of a mm)" {
		t.Fatal(got)
	}
}

func TestWalk8AShareThatHoldsItsTotalDoesNotSayItAgain(t *testing.T) {
	share := "91.6% (49,103 of 53,623 invoices)"
	total := "53,623 invoices after the clean rules (5 order lines left out)"
	p := Phrases{"share_invoices_united_kingdom": share, "total_invoices": total}
	got := dropRepeatedTotal("The United Kingdom accounted for "+share+" of "+total+".", p)
	if got != "The United Kingdom accounted for "+share+" after the clean rules (5 order lines left out)." {
		t.Fatal(got)
	}
}

func TestWalk8DistinctProductsSayWhatTheyCount(t *testing.T) {
	c := Checked{Table: &Table{}, Plan: Plan{Measures: []Measure{{Name: "distinct_products", Measure: "distinct:description"}}}}
	if got := c.phraseOf("distinct_products", 4103, Numbers{}); got != "4,103 distinct products (counted by description)" {
		t.Fatal(got)
	}
	c.Plan.Measures[0] = Measure{Name: "invoices", Measure: "distinct:invoice"}
	if got := c.phraseOf("invoices", 49103, Numbers{}); got != "49,103 invoices" {
		t.Fatal(got)
	}
}
