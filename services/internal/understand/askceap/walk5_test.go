package askceap

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func shopScope() *Scope {
	return &Scope{
		Family: "olist_orders_full", Unit: "ops", CubeAt: "2026-12-01T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_olist_order_items__cube", Dataset: "olist_order_items", Version: 1, Cube: true, Shape: "transaction", Noun: "order lines",
				Time: "shipping_limit_date", Measures: []string{"price"}, Columns: []Column{{Name: "kind", Type: "string"}, {Name: "band", Type: "string"}}},
			{Name: "ds_olist_order_items", Dataset: "olist_order_items", Version: 1, Noun: "order lines",
				Columns: []Column{{Name: "order_id", Type: "string", Hidden: true}, {Name: "price", Type: "double", Distinct: 5000, Full: true},
					{Name: "shipping_limit_date", Type: "timestamp", Time: true}, {Name: "order_purchase_timestamp", Type: "timestamp", Time: true, Words: "order purchase timestamp"}},
				Link: &Lookup{Name: "orders", Dataset: "olist_orders_full", Version: 1, On: "order_id", Key: `"order_id"`,
					Columns: []Column{{Name: "order_purchase_timestamp", Type: "timestamp", Time: true}}}},
			{Name: "ds_olist_orders_full", Dataset: "olist_orders_full", Version: 1, Noun: "orders",
				Columns: []Column{{Name: "order_status", Type: "string", Distinct: 8, Values: []string{"delivered", "shipped", "canceled"}, Full: true},
					{Name: "order_delivered_customer_date", Type: "timestamp", Time: true}, {Name: "order_estimated_delivery_date", Type: "timestamp", Time: true},
					{Name: "order_purchase_timestamp", Type: "timestamp", Time: true}}},
			{Name: "ds_olist_customers", Dataset: "olist_customers", Version: 1, Noun: "customers", People: "customer_unique_id",
				Columns: []Column{{Name: "customer_unique_id", Type: "string", Hidden: true}, {Name: "customer_state", Type: "string", Distinct: 27, Values: []string{"SP", "RJ"}, Full: true}}},
			{Name: "ds_telco_complaints", Dataset: "telco_complaints", Version: 1, Noun: "complaints",
				Columns: []Column{{Name: "channel", Type: "string", Distinct: 3, Values: []string{"call", "app", "shop"}, Full: true}}},
			{Name: "ds_telco_network", Dataset: "telco_network", Version: 1, Noun: "network",
				Columns: []Column{{Name: "level", Type: "string", Distinct: 3, Values: []string{"INFO", "WARN", "ERROR"}, Full: true}}},
		},
	}
}

func shopCall(text string) *Call {
	return &Call{Scope: shopScope(), Allowed: []string{"olist_order_items", "olist_orders_full", "olist_customers", "telco_complaints", "telco_network"}, Analyse: true, Request: Request{Text: text}}
}

func askAndRead(r *rig, text string) (Answer, error) {
	ans, err := r.asker.Ask(context.Background(), shopCall(text))
	if err != nil || ans.State != StateRunning {
		return ans, err
	}
	done, _, err := r.asker.Resume(context.Background(), shopCall(""), ans.AskID)
	return done, err
}

func oneRow(n string) func(string) [][]string {
	return func(sql string) [][]string {
		if strings.Contains(sql, "AS hidden") {
			return [][]string{{"0"}}
		}
		return [][]string{{n, n}}
	}
}

func TestWalk5LateDeliveriesCompareTwoTimeColumns(t *testing.T) {
	p := Plan{Table: "ds_olist_orders_full", Measures: []Measure{{Name: "late_deliveries", Measure: "count", Column: "order_status"}}, Limit: 1,
		Filters: []Filter{{Column: "order_delivered_customer_date", Op: ">", Value: "order_estimated_delivery_date"}, {Column: "order_status", Op: "=", Value: "delivered"}}}
	r := newRig(planReply(p), "There were {late_deliveries}.")
	r.runner.answers = oneRow("7826")
	ans, err := askAndRead(r, "How many orders were delivered late?")
	if err != nil || ans.State != StateAnswered || ans.Numbers["late_deliveries"] != 7826 {
		t.Fatalf("%+v %v", ans, err)
	}
	want := `try(CAST(c."order_delivered_customer_date" AS timestamp)) > try(CAST(c."order_estimated_delivery_date" AS timestamp))`
	if !strings.Contains(ans.SQL, want) || strings.Contains(ans.SQL, "'order_estimated_delivery_date'") || !strings.Contains(ans.ReadAs, "is after order estimated delivery date") {
		t.Fatalf("sql %s read as %q", ans.SQL, ans.ReadAs)
	}
}

func TestWalk5ATimeFilterOnAWordIsRefusedAndNumbersDoNotCompareWithTimes(t *testing.T) {
	var ref *Refusal
	_, err := Check(shopScope(), Plan{Table: "ds_olist_orders_full", Measures: []Measure{{Name: "orders", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "order_purchase_timestamp", Op: "=", Value: "late"}}})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "is a time") {
		t.Fatalf("%v", err)
	}
	_, err = Check(shopScope(), Plan{Table: "ds_olist_order_items", Measures: []Measure{{Name: "lines", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "price", Op: ">", Value: map[string]any{"column": "shipping_limit_date"}}}})
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "do not compare") {
		t.Fatalf("%v", err)
	}
}

func TestWalk5PhoneReadsAsTheCallChannel(t *testing.T) {
	p := Plan{Table: "ds_telco_complaints", Measures: []Measure{{Name: "complaints", Measure: "count", Column: "channel"}}, Limit: 1,
		Filters: []Filter{{Column: "channel", Op: "=", Value: "phone"}}}
	r := newRig(planReply(p), "There were {complaints} by call.")
	r.runner.answers = oneRow("414")
	ans, err := askAndRead(r, "How many complaints came by phone?")
	if err != nil || ans.State != StateAnswered || ans.Numbers["complaints"] != 414 || !strings.Contains(ans.ReadAs, "channel is call") {
		t.Fatalf("%+v %v", ans, err)
	}
	if !containsLine(ans.Limits, "CEAP read phone in the question as channel call.") {
		t.Fatalf("limits %v", ans.Limits)
	}
	if strings.Contains(ans.SQL, `COUNT(c."channel")`) {
		t.Fatalf("a count of a full column must count rows: %s", ans.SQL)
	}
}

func TestWalk5ACountOfAFullColumnIsACountOfRows(t *testing.T) {
	c, err := Check(shopScope(), Plan{Table: "ds_telco_complaints", Measures: []Measure{{Name: "complaints", Measure: "count", Column: "channel"}}, Limit: 1})
	if err != nil || ReadAs(&c) != "the count of complaints in complaints data" {
		t.Fatalf("%q %v", ReadAs(&c), err)
	}
}

func TestWalk5CustomersByStateCountUniquePeople(t *testing.T) {
	p := Plan{Table: "ds_olist_customers", Measures: []Measure{{Name: "customers", Measure: "count", Column: "customer_state"}}, Groups: []string{"customer_state"},
		Order: []Order{{Column: "customers", Desc: true}}, Limit: 1}
	c, err := Check(shopScope(), p)
	if err != nil {
		t.Fatal(err)
	}
	q := Render(&c)
	if !strings.Contains(q.SQL, `COUNT(DISTINCT c."customer_unique_id") AS "customers"`) || ReadAs(&c) != "the count of unique customers in customers data, by customer state" {
		t.Fatalf("%s %q", q.SQL, ReadAs(&c))
	}
}

func TestWalk5OrderLinesIn2018UseTheOrderPurchaseTime(t *testing.T) {
	cubePlan := Plan{Table: "ds_olist_order_items__cube", Grain: "day", Measures: []Measure{{Name: "total_price", Measure: "sum:price"}},
		Filters: []Filter{{Column: "year", Op: "=", Value: "2018"}}, Limit: 1}
	basePlan := Plan{Table: "ds_olist_order_items", Measures: []Measure{{Name: "total_price", Measure: "sum", Column: "price"}},
		Filters: []Filter{{Column: "year:order_purchase_timestamp", Op: "=", Value: "2018"}}, Limit: 1}
	r := newRig(planReply(cubePlan), planReply(basePlan), "The total price was {total_price}.")
	r.runner.answers = oneRow("7386050.8")
	ans, err := askAndRead(r, "What was the total price of order lines in 2018?")
	if err != nil || ans.State != StateAnswered || ans.Numbers["total_price"] != 7386050.8 {
		t.Fatalf("%+v %v", ans, err)
	}
	if !strings.Contains(r.model.prompts[1], "order_purchase_timestamp") || !strings.Contains(ans.SQL, `JOIN (SELECT "order_id" AS k, max("order_purchase_timestamp")`) ||
		!strings.Contains(ans.SQL, `date_format(try(CAST(z."order_purchase_timestamp" AS timestamp)), '%Y') = '2018'`) || len(ans.Read) != 2 {
		t.Fatalf("retry %s sql %s read %v", r.model.prompts[1], ans.SQL, ans.Read)
	}
	c, err := Check(shopScope(), cubePlan)
	if err != nil || CheckAgainstQuestion("What was the total price by shipping limit date in 2018?", shopScope(), &c) != nil {
		t.Fatalf("a question that names the shipping limit was refused: %v", err)
	}
}

func TestWalk5ANounAfterACountPhraseFallsBackToCodeText(t *testing.T) {
	p := Plan{Table: "ds_telco_network", Measures: []Measure{{Name: "error_lines", Measure: "count", Column: "level"}}, Limit: 1,
		Filters: []Filter{{Column: "level", Op: "=", Value: "ERROR"}}}
	r := newRig(planReply(p), "There were {error_lines} networks at ERROR level.")
	r.runner.answers = oneRow("796")
	ans, err := askAndRead(r, "How many ERROR lines are in the network log?")
	if err != nil || strings.Contains(ans.Text, "lines networks") || !strings.Contains(ans.Text, "796 error lines") {
		t.Fatalf("%q %v", ans.Text, err)
	}
}

func TestWalk5ACubeThatCountsOrderLinesOnThePurchaseDateMayAnswerByYear(t *testing.T) {
	s := shopScope()
	s.Tables[0].Time = "order_purchase_timestamp"
	c, err := Check(s, Plan{Table: "ds_olist_order_items__cube", Grain: "day", Measures: []Measure{{Name: "total_price", Measure: "sum:price"}},
		Filters: []Filter{{Column: "year", Op: "=", Value: "2018"}}, Limit: 1})
	if err != nil || CheckAgainstQuestion("What was the total price of order lines in 2018?", s, &c) != nil {
		t.Fatalf("a cube on the purchase date was refused: %v", err)
	}
}
