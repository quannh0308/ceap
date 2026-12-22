package askceap

import (
	"strings"
	"testing"
)

func walk9Scope() *Scope {
	return &Scope{
		Family: "walk9", Unit: "ops", CubeAt: "2026-12-21T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_weather_central_park", Dataset: "weather_central_park", Version: 2, Noun: "observation", Rows: 57510, PeopleFree: true, MainTime: "date",
				Columns: []Column{{Name: "date", Type: "bigint", Time: true, DayNumber: true, Distinct: 57510}, {Name: "element", Type: "string", Distinct: 59, Values: []string{"PRCP", "SNOW"}},
					{Name: "data_value", Type: "bigint", Distinct: 2056}}},
			{Name: "ds_paysim_full", Dataset: "paysim_full", Version: 2, Noun: "transaction", Rows: 6362620,
				Columns: []Column{{Name: "is_flagged_fraud", Type: "bigint", Distinct: 2, Values: []string{"0", "1"}}, {Name: "type", Type: "string", Distinct: 5, Values: []string{"TRANSFER", "PAYMENT"}}}},
			{Name: "ds_ibm_telco_churn", Dataset: "ibm_telco_churn", Version: 2, Noun: "subscriber", Rows: 7043,
				Columns: []Column{{Name: "contract", Type: "string", Distinct: 3, Values: []string{"Month-to-month", "One year", "Two year"}},
					{Name: "monthly_charges", Type: "double", Distinct: 1578}, {Name: "churn", Type: "boolean", Distinct: 2}}},
			{Name: "ds_online_retail_full", Dataset: "online_retail_full", Version: 2, Noun: "order line", Rows: 1067371, MainTime: "invoice_date",
				Columns: []Column{{Name: "invoice_date", Type: "timestamp", Time: true, Distinct: 47000}, {Name: "quantity", Type: "bigint", Distinct: 1000},
					{Name: "description", Type: "string", Distinct: 5400}, {Name: "invoice", Type: "string", Distinct: 53628}, {Name: "country", Type: "string", Distinct: 43}}},
			{Name: "ds_olist_orders", Dataset: "olist_orders", Version: 2, Noun: "order", Rows: 99441, MainTime: "order_purchase_timestamp",
				Columns: []Column{{Name: "order_id", Type: "string", Distinct: 99441, Hidden: true}, {Name: "order_status", Type: "string", Distinct: 8, Values: []string{"delivered", "shipped"}},
					{Name: "order_purchase_timestamp", Type: "timestamp", Time: true}, {Name: "order_delivered_customer_date", Type: "timestamp", Time: true, Words: "order delivered customer date"}}},
			{Name: "ds_olist_order_reviews", Dataset: "olist_order_reviews", Version: 2, Noun: "review", Rows: 99224,
				Columns: []Column{{Name: "review_id", Type: "string", Distinct: 98410, Hidden: true}, {Name: "review_score", Type: "bigint", Distinct: 5}}},
		},
	}
}

func checkWalk9(t *testing.T, text string, p Plan) (Checked, Query) {
	t.Helper()
	s := walk9Scope()
	c, err := Check(s, p)
	if err == nil {
		err = CheckAgainstQuestion(text, s, &c)
	}
	if err != nil {
		t.Fatal(err)
	}
	q := Render(&c)
	return c, q
}

func TestWalk9RainDaysCountDaysAndWeatherKeepsNoFloor(t *testing.T) {
	c, q := checkWalk9(t, "On how many days did it rain in Central Park in 2023?", Plan{Table: "ds_weather_central_park",
		Measures: []Measure{{Name: "days_with_rain", Measure: "count"}}, Groups: []string{"day:date"}, Order: []Order{{Column: "day:date"}}, Limit: 100,
		Filters: []Filter{{Column: "data_value", Op: ">", Value: 0.0}, {Column: "element", Op: "=", Value: "PRCP"}, {Column: "year:date", Op: "=", Value: "2023"}}})
	want := `COUNT(DISTINCT date_format(try(date_parse(CAST(c."date" AS varchar), '%Y%m%d')), '%Y-%m-%d')) AS "days_with_rain"`
	if !strings.Contains(q.SQL, want) || strings.Contains(q.SQL, "GROUP BY") || !strings.Contains(q.SQL, "HAVING COUNT(*) >= 1 ") || q.Hidden != "" {
		t.Fatalf("%s | hidden %q", q.SQL, q.Hidden)
	}
	r := &Result{Groups: ReadRows(&c, [][]string{{"123", "123"}})}
	if len(r.Groups) != 1 {
		t.Fatalf("a weather count under 20 rows was dropped: %+v", r.Groups)
	}
	p := BuildPhrases(&c, BuildNumbers(&c, r))
	if got := FillCode(DefaultText(&c, r), p); got != "There were 123 days with rain where data value is over 0.0 mm and element is PRCP, in 2023." {
		t.Fatalf("%q", got)
	}
}

func TestWalk9ATableOfPeopleKeepsTheFloorOnATotal(t *testing.T) {
	c, q := checkWalk9(t, "How many transactions were flagged as fraud by the system?", Plan{Table: "ds_paysim_full",
		Measures: []Measure{{Name: "flagged", Measure: "count"}}, Filters: []Filter{{Column: "is_flagged_fraud", Op: "=", Value: 1.0}}, Limit: 1})
	if !strings.Contains(q.SQL, "HAVING COUNT(*) >= 20") || q.Hidden == "" {
		t.Fatalf("%s", q.SQL)
	}
	if got := ReadRows(&c, [][]string{{"16", "16"}}); len(got) != 0 {
		t.Fatalf("16 transactions of people were shown: %+v", got)
	}
}

func TestWalk9TheTextMustSayWhatItCounted(t *testing.T) {
	c, _ := checkWalk9(t, "How many customers have a two year contract?", Plan{Table: "ds_ibm_telco_churn",
		Measures: []Measure{{Name: "customers", Measure: "count"}}, Filters: []Filter{{Column: "contract", Op: "=", Value: "Two year"}}, Limit: 1})
	p := Phrases{"customers": "1,695 customers"}
	if err := c.checkSubject("There were 1,695 customers.", p); err == nil {
		t.Fatal("a text that drops the contract passed")
	}
	if err := c.checkSubject("There were 1,695 customers with a Two year contract.", p); err != nil {
		t.Fatal(err)
	}
	r := &Result{Groups: []Group{{Values: map[string]float64{"customers": 1695}, Rows: 1695}}}
	if got := FillCode(DefaultText(&c, r), p); got != "There were 1,695 customers where contract is Two year." {
		t.Fatalf("%q", got)
	}
}

func TestWalk9AMeanIsNoCountOfThings(t *testing.T) {
	c, _ := checkWalk9(t, "What is the average monthly charge of customers who churned?", Plan{Table: "ds_ibm_telco_churn",
		Measures: []Measure{{Name: "avg_monthly_charges", Measure: "avg", Column: "monthly_charges"}}, Filters: []Filter{{Column: "churn", Op: "=", Value: true}}, Limit: 1})
	p := Phrases{"avg_monthly_charges": "74.44"}
	if err := c.checkThereWere("There were 74.44 in mean monthly charges for subscribers who churned.", p); err == nil {
		t.Fatal("there were before a mean passed")
	}
	if err := c.checkThereWere("The mean monthly charge of subscribers who churned was 74.44.", p); err != nil {
		t.Fatal(err)
	}
}

func TestWalk9AWholeMonthOrYearRangeIsNamed(t *testing.T) {
	c, _ := checkWalk9(t, "What was the total quantity sold in November 2011?", Plan{Table: "ds_online_retail_full",
		Measures: []Measure{{Name: "total_quantity", Measure: "sum", Column: "quantity"}}, Filters: []Filter{{Column: "invoice_date", Op: "between", Value: []any{"2011-11-01", "2011-11-30"}}}, Limit: 1})
	r := &Result{Groups: []Group{{Values: map[string]float64{"total_quantity": 740286}, Rows: 30000}}}
	p := BuildPhrases(&c, BuildNumbers(&c, r))
	if p["invoice_date_2011_11"] != "November 2011" {
		t.Fatalf("%q", p)
	}
	if err := c.checkSubject("The total quantity in order line data from "+p["total_quantity"]+" was recorded during the specified period.", p); err == nil {
		t.Fatal("a sentence with no month passed")
	}
	if got := FillCode(DefaultText(&c, r), p); got != "The total quantity in November 2011 was 740,286." {
		t.Fatalf("%q", got)
	}
	y, _ := checkWalk9(t, "How many distinct products were sold in 2011?", Plan{Table: "ds_online_retail_full",
		Measures: []Measure{{Name: "distinct_products", Measure: "distinct:description"}}, Filters: []Filter{{Column: "invoice_date", Op: "between", Value: []any{"2011-01-01", "2011-12-31"}}}, Limit: 1})
	ry := &Result{Groups: []Group{{Values: map[string]float64{"distinct_products": 4103}, Rows: 500000}}}
	if got := FillCode(DefaultText(&y, ry), BuildPhrases(&y, BuildNumbers(&y, ry))); got != "There were 4,103 distinct products (counted by description) in 2011." {
		t.Fatalf("%q", got)
	}
}

func TestWalk9AnotherTimeColumnAndDistinctOwnIDsAreNamed(t *testing.T) {
	c, _ := checkWalk9(t, "How many orders were delivered in 2017?", Plan{Table: "ds_olist_orders", Measures: []Measure{{Name: "orders", Measure: "distinct:order_id"}},
		Filters: []Filter{{Column: "order_status", Op: "=", Value: "delivered"}, {Column: "year:order_delivered_customer_date", Op: "=", Value: "2017"}}, Limit: 1})
	r := &Result{Groups: []Group{{Values: map[string]float64{"orders": 40930}, Rows: 40930}}}
	p := BuildPhrases(&c, BuildNumbers(&c, r))
	if p["year_order_delivered_customer_date_2017"] != "2017 (by order delivered customer date)" {
		t.Fatalf("%q", p)
	}
	v, _ := checkWalk9(t, "How many reviews have a score of 1?", Plan{Table: "ds_olist_order_reviews", Measures: []Measure{{Name: "reviews", Measure: "distinct:review_id"}},
		Filters: []Filter{{Column: "review_score", Op: "=", Value: 1.0}}, Limit: 1})
	if got := v.valuePhrase(v.Plan.Measures[0], 11282); got != "11,282 reviews (distinct review ids)" {
		t.Fatalf("%q", got)
	}
}

func TestWalk9AShareThatHoldsTheCountIsNotFollowedByTheCountAgain(t *testing.T) {
	p := Phrases{"share_invoices_united_kingdom": "91.6% (49,103 of 53,623 invoices)", "invoices_united_kingdom": "49,103 invoices"}
	in := "The United Kingdom accounted for 91.6% (49,103 of 53,623 invoices) after the clean rules (5 order lines left out). There were 49,103 invoices in the United Kingdom."
	if got := dropRepeatedCount(in, p); got != "The United Kingdom accounted for 91.6% (49,103 of 53,623 invoices) after the clean rules (5 order lines left out)." {
		t.Fatalf("%q", got)
	}
}
