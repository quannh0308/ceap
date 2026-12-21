package askceap

import (
	"strings"
	"testing"
)

func walk6Scope() *Scope {
	return &Scope{
		Family: "walk6", Unit: "ops", CubeAt: "2026-12-21T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_olist_orders", Dataset: "olist_orders", Version: 2, Noun: "orders", Rows: 99441,
				Columns: []Column{{Name: "order_id", Type: "string", Hidden: true, Distinct: 99441},
					{Name: "order_status", Type: "string", Distinct: 8, Values: []string{"delivered", "shipped", "canceled"}, Full: true},
					{Name: "order_delivered_carrier_date", Type: "timestamp", Time: true}, {Name: "order_delivered_customer_date", Type: "timestamp", Time: true},
					{Name: "order_estimated_delivery_date", Type: "timestamp", Time: true}}},
			{Name: "ds_online_retail_full", Dataset: "online_retail_full", Version: 2, Rows: 1067371,
				Columns: []Column{{Name: "invoice", Type: "string", Hidden: true, Distinct: 53628}, {Name: "invoice_date", Type: "timestamp", Time: true},
					{Name: "country", Type: "string", Distinct: 43, Full: true}, {Name: "price", Type: "double", Distinct: 2800, Full: true}}},
			{Name: "ds_card_history", Dataset: "card_history", Version: 8, Noun: "payments", Rows: 24937300,
				Columns: []Column{{Name: "mcc", Type: "integer", Distinct: 109}, {Name: "is_fraud", Type: "integer", Distinct: 2, Values: []string{"0", "1"}, Full: true},
					{Name: "amount", Type: "double", Distinct: 90000}}},
			{Name: "ds_nyc_yellow__cube", Dataset: "nyc_yellow", Version: 2, Cube: true, Shape: "trip", Noun: "rides", Time: "tpep_pickup_datetime",
				Measures: []string{"tip_amount", "fare_amount"}, ByValue: []string{"payment_type"}, Columns: []Column{{Name: "kind", Type: "string"}, {Name: "band", Type: "string"}}},
			{Name: "ds_nyc_yellow", Dataset: "nyc_yellow", Version: 2, Noun: "rides", Rows: 1500000000,
				Columns: []Column{{Name: "tpep_pickup_datetime", Type: "timestamp", Time: true}, {Name: "payment_type", Type: "bigint", Distinct: 6, Values: []string{"1", "2", "3", "4"}},
					{Name: "tip_amount", Type: "double", Distinct: 4000}, {Name: "pu_location_id", Type: "bigint", Distinct: 263}}},
			{Name: "ds_weather_central_park", Dataset: "weather_central_park", Version: 2, Rows: 466034,
				Columns: []Column{{Name: "date", Type: "bigint", Time: true, DayNumber: true, Distinct: 57000}, {Name: "element", Type: "string", Distinct: 9, Values: []string{"TMAX", "TMIN", "PRCP"}},
					{Name: "data_value", Type: "bigint", Distinct: 900}}},
		},
	}
}

func checkSQL(t *testing.T, text string, p Plan) (c Checked, sql string) {
	t.Helper()
	s := walk6Scope()
	c, err := Check(s, p)
	if err == nil && text != "" {
		err = CheckAgainstQuestion(text, s, &c)
	}
	if err != nil {
		t.Fatalf("%v", err)
	}
	return c, Render(&c).SQL
}

func TestWalk6LateOrdersReadTheCustomerDeliveryDate(t *testing.T) {
	late := Filter{Column: "order_delivered_carrier_date", Op: ">", Value: map[string]any{"column": "order_estimated_delivery_date"}}
	for text, filters := range map[string][]Filter{
		"How many orders were delivered late?":                                    {late, {Column: "order_status", Op: "=", Value: "delivered"}},
		"How many orders reached the customer after the estimated delivery date?": {late},
	} {
		c, sql := checkSQL(t, text, Plan{Table: "ds_olist_orders", Measures: []Measure{{Name: "late_orders", Measure: "count"}}, Limit: 1, Filters: filters})
		if strings.Contains(sql, "carrier") || !strings.Contains(sql, `try(CAST(c."order_delivered_customer_date" AS timestamp)) > try(CAST(c."order_estimated_delivery_date" AS timestamp))`) {
			t.Fatalf("%s: %s", text, sql)
		}
		if !strings.Contains(ReadAs(&c), "order delivered customer date is after") || len(c.Notes) != 1 {
			t.Fatalf("%q %v", ReadAs(&c), c.Notes)
		}
	}
}

func TestWalk6AQuestionAboutTheCarrierKeepsTheCarrierDate(t *testing.T) {
	_, sql := checkSQL(t, "How many orders were handed to the carrier after the estimated delivery date?", Plan{Table: "ds_olist_orders",
		Measures: []Measure{{Name: "late_orders", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "order_delivered_carrier_date", Op: ">", Value: map[string]any{"column": "order_estimated_delivery_date"}}}})
	if !strings.Contains(sql, "order_delivered_carrier_date") {
		t.Fatal(sql)
	}
}

func TestWalk6InvoicesCountDistinctInvoiceIDs(t *testing.T) {
	c, sql := checkSQL(t, "How many invoices were there in 2010?", Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "invoices", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "year:invoice_date", Op: "=", Value: "2010"}}})
	if !strings.Contains(sql, `COUNT(DISTINCT c."invoice") AS "invoices"`) || ReadAs(&c) != "the count of distinct invoices, where year of invoice date is 2010" {
		t.Fatalf("%s %q", sql, ReadAs(&c))
	}
	for _, m := range []Measure{{Name: "distinct_invoices", Measure: "count"}, {Name: "n", Measure: "count", Column: "invoice"}, {Name: "invoices", Measure: "people", Column: "invoice"}} {
		_, sql = checkSQL(t, "", Plan{Table: "ds_online_retail_full", Measures: []Measure{m}, Groups: []string{"country"},
			Order: []Order{{Column: m.Name, Desc: true}}, Limit: 1})
		if !strings.Contains(sql, `COUNT(DISTINCT c."invoice")`) {
			t.Fatalf("%+v: %s", m, sql)
		}
	}
}

func TestWalk6AnIDThatHoldsOneValuePerRowCountsRows(t *testing.T) {
	_, sql := checkSQL(t, "", Plan{Table: "ds_olist_orders", Measures: []Measure{{Name: "orders", Measure: "count"}}, Limit: 1})
	if strings.Contains(sql, "DISTINCT") {
		t.Fatal(sql)
	}
	_, sql = checkSQL(t, "", Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "lines", Measure: "count"}}, Limit: 1})
	if strings.Contains(sql, "DISTINCT") {
		t.Fatal(sql)
	}
}

func TestWalk6AShareOfAFlagWithAFilterOnItIsItsMean(t *testing.T) {
	c, sql := checkSQL(t, "", Plan{Table: "ds_card_history", Measures: []Measure{{Name: "fraud_share", Measure: "share", Column: "is_fraud"}}, Limit: 0,
		Filters: []Filter{{Column: "mcc", Op: "=", Value: 5192.0}, {Column: "is_fraud", Op: "=", Value: 1.0}}})
	if !strings.Contains(sql, `avg(CAST(c."is_fraud" AS double))`) || strings.Contains(sql, `c."is_fraud" =`) || c.Plan.Limit != 1 {
		t.Fatalf("%s %+v", sql, c.Plan)
	}
}

func TestWalk6AMeanOnTheByValueGrainMovesToTheBaseTable(t *testing.T) {
	c, sql := checkSQL(t, "What was the average tip on rides paid by card in 2014?", Plan{Table: "ds_nyc_yellow__cube", Grain: "by_value",
		Measures: []Measure{{Name: "mean_tip", Measure: "mean:tip_amount"}}, Limit: 1,
		Filters: []Filter{{Column: "kind", Op: "=", Value: "payment_type"}, {Column: "band", Op: "=", Value: "1"}, {Column: "year", Op: "=", Value: "2014"}}})
	if c.Table.Name != "ds_nyc_yellow" || !strings.Contains(sql, `avg(CAST(c."tip_amount" AS double))`) ||
		!strings.Contains(sql, `date_format(try(CAST(c."tpep_pickup_datetime" AS timestamp)), '%Y') = '2014'`) || !strings.Contains(sql, `c."payment_type"`) {
		t.Fatal(sql)
	}
}

func TestWalk6ARowCountOnTheByValueGrainStaysOnTheCube(t *testing.T) {
	p := Plan{Table: "ds_nyc_yellow__cube", Grain: "by_value", Measures: []Measure{{Name: "rides", Measure: "rows"}}, Limit: 1,
		Filters: []Filter{{Column: "kind", Op: "=", Value: "payment_type"}, {Column: "band", Op: "=", Value: "1"}}}
	if got := foldByValueToBase(walk6Scope(), p); got.Table != p.Table {
		t.Fatalf("%+v", got)
	}
}

func TestWalk6ADayNumberColumnCutsByYear(t *testing.T) {
	_, sql := checkSQL(t, "What was the highest TMAX value at Central Park in 2023?", Plan{Table: "ds_weather_central_park",
		Measures: []Measure{{Name: "highest", Measure: "max", Column: "data_value"}}, Limit: 1,
		Filters: []Filter{{Column: "element", Op: "=", Value: "TMAX"}, {Column: "year:date", Op: "=", Value: "2023"}}})
	if !strings.Contains(sql, `date_format(try(date_parse(CAST(c."date" AS varchar), '%Y%m%d')), '%Y') = '2023'`) {
		t.Fatal(sql)
	}
}

func TestWalk6AShareOfAFlagThatKeepsFalseIsNotFolded(t *testing.T) {
	c := Checked{Plan: Plan{Table: "ds_card_history", Measures: []Measure{{Name: "legit_share", Measure: "share", Column: "is_fraud"}}, Limit: 1,
		Filters: []Filter{{Column: "is_fraud", Op: "=", Value: 0.0}}}, Table: &walk6Scope().Tables[2]}
	c.foldFlagShare()
	if c.Plan.Measures[0].Measure != "share" || len(c.Plan.Filters) != 1 {
		t.Fatalf("%+v", c.Plan)
	}
}

func TestWalk6TheAnswerNamesItsFirstGroup(t *testing.T) {
	groups := []Group{{Keys: []string{"United Kingdom"}}, {Keys: []string{"Germany"}}}
	if CheckWords("There were 49,103 invoices.", "the count of distinct invoices, by country", Phrases{"n": "49,103 invoices"}, groups, nil, nil) == nil {
		t.Fatal("a text with no country passed")
	}
	if err := CheckWords("The United Kingdom had 49,103 invoices.", "the count of distinct invoices, by country", Phrases{"n": "49,103 invoices"}, groups, nil, nil); err != nil {
		t.Fatal(err)
	}
}

func TestWalk6CardRidesNeedThePaymentFilter(t *testing.T) {
	s := walk6Scope()
	c, err := Check(s, Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "mean_tip", Measure: "avg", Column: "tip_amount"}}, Limit: 1,
		Filters: []Filter{{Column: "year:tpep_pickup_datetime", Op: "=", Value: "2014"}}})
	if err != nil || CheckAgainstQuestion("Mean tip of card rides in 2014", s, &c) == nil {
		t.Fatalf("a plan over every payment passed: %v", err)
	}
}

func TestWalk6ADayNumberRangeNamesItsYear(t *testing.T) {
	s := walk6Scope()
	c, err := Check(s, Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "highest", Measure: "max", Column: "data_value"}}, Limit: 1,
		Filters: []Filter{{Column: "element", Op: "=", Value: "TMAX"}, {Column: "date", Op: "between", Value: []any{20230101.0, 20231231.0}}}})
	if err == nil {
		err = CheckAgainstQuestion("Highest TMAX at Central Park during 2023", s, &c)
	}
	if err != nil || !strings.Contains(Render(&c).SQL, `c."date" BETWEEN 20230101 AND 20231231`) {
		t.Fatalf("%v %s", err, Render(&c).SQL)
	}
}

func TestWalk6AHiddenCustomerDateRefusesTheCarrierDate(t *testing.T) {
	s := walk6Scope()
	s.Tables[0].Columns[3].Hidden = true
	c, err := Check(s, Plan{Table: "ds_olist_orders", Measures: []Measure{{Name: "late", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "order_delivered_carrier_date", Op: ">", Value: map[string]any{"column": "order_estimated_delivery_date"}}}})
	if err != nil {
		t.Fatal(err)
	}
	err = CheckAgainstQuestion("How many orders reached the customer after the estimated delivery date?", s, &c)
	if err == nil || !strings.Contains(err.Error(), "may not read order_delivered_customer_date") {
		t.Fatalf("%v", err)
	}
}

func TestWalk6AMaximumTemperatureIsTMAXAndADayReadsInFull(t *testing.T) {
	c, _ := checkSQL(t, "What was the highest maximum temperature in Central Park in 2023?", Plan{Table: "ds_weather_central_park",
		Measures: []Measure{{Name: "highest", Measure: "max", Column: "data_value"}}, Limit: 1,
		Filters: []Filter{{Column: "element", Op: "=", Value: "TMAX"}, {Column: "date", Op: "between", Value: []any{20230101.0, 20231231.0}}}})
	if got := ReadAs(&c); !strings.Contains(got, "date is from 20230101 to 20231231") {
		t.Fatal(got)
	}
}

func TestWalk6AGuessedZoneIDIsRefused(t *testing.T) {
	s := walk6Scope()
	p := Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "rides", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "pu_location_id", Op: "=", Value: 132.0}, {Column: "year:tpep_pickup_datetime", Op: "=", Value: "2016"}}}
	c, err := Check(s, p)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckAgainstQuestion("How many rides were picked up at JFK Airport in 2016?", s, &c); err == nil || !strings.Contains(err.Error(), "id the question does not write") {
		t.Fatalf("%v", err)
	}
	c, _ = Check(s, p)
	if err := CheckAgainstQuestion("How many rides were picked up in zone 132 in 2016?", s, &c); err != nil {
		t.Fatal(err)
	}
}

func TestWalk6CustomersByStateCountTheirUniqueID(t *testing.T) {
	s := &Scope{Family: "olist", Tables: []Table{{Name: "ds_olist_customers", Dataset: "olist_customers", Version: 2, Noun: "customers", Rows: 99441,
		Columns: []Column{{Name: "customer_id", Type: "string", Hidden: true, Distinct: 99441}, {Name: "customer_unique_id", Type: "string", Hidden: true, Distinct: 96096},
			{Name: "customer_state", Type: "string", Distinct: 27, Full: true}}}}}
	for _, m := range []Measure{{Name: "customers", Measure: "count"}, {Name: "customers", Measure: "people"}} {
		c, err := Check(s, Plan{Table: "ds_olist_customers", Measures: []Measure{m}, Groups: []string{"customer_state"}, Order: []Order{{Column: "customers", Desc: true}}, Limit: 1})
		if err != nil || !strings.Contains(Render(&c).SQL, `COUNT(DISTINCT c."customer_unique_id")`) {
			t.Fatalf("%+v: %v", m, err)
		}
	}
}

func TestWalk6OneHiddenGroupIsSingular(t *testing.T) {
	c := Checked{Table: &Table{}}
	if got := c.phraseOf("hidden_groups", 1, nil); got != "1 small group hidden" {
		t.Fatal(got)
	}
}

func TestWalk6ACountOfACategoryIsNotADistinctCount(t *testing.T) {
	s := &Scope{Family: "ibm", Tables: []Table{{Name: "ds_ibm", Dataset: "ibm", Version: 2, Noun: "subscribers", Rows: 7043,
		Columns: []Column{{Name: "contract", Type: "string", Distinct: 3, Values: []string{"Month-to-month", "One year", "Two year"}, Full: true},
			{Name: "tenure", Type: "bigint", Distinct: 73, Full: true}}}}}
	for _, m := range []Measure{{Name: "subscribers", Measure: "count", Column: "contract"}, {Name: "customers", Measure: "count", Column: "tenure"}, {Name: "contracts", Measure: "count"}} {
		c, err := Check(s, Plan{Table: "ds_ibm", Measures: []Measure{m}, Limit: 1})
		if err != nil || strings.Contains(Render(&c).SQL, "DISTINCT") {
			t.Fatalf("%+v: %v %s", m, err, Render(&c).SQL)
		}
	}
}

func TestWalk6ACountUnderCleanRulesSaysWhatItLeavesOut(t *testing.T) {
	s := walk6Scope()
	s.Tables[2].Rules = `(NOT (coalesce(CAST("amount" AS double) < 0, false)))`
	c, _ := checkSQL(t, "", Plan{Table: "ds_card_history", Measures: []Measure{{Name: "payments", Measure: "count"}}, Limit: 1})
	c.Table = &s.Tables[2]
	if q := Render(&c); !strings.Contains(q.Kept, "AS left_out") {
		t.Fatalf("%+v", q)
	}
	if got := c.afterClean("payments", c.Plan.Measures[0], Numbers{LeftOutName: 82163}); got != " after the clean rules (82,163 payments left out)" {
		t.Fatal(got)
	}
}
