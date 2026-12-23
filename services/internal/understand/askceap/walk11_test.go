package askceap

import (
	"context"
	"strings"
	"testing"
)

func TestWalk11AMeasurementPlanPicksOneSeries(t *testing.T) {
	for text, plan := range map[string]Plan{
		"Days over 30 degrees max in Central Park in 2023": {Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
			Filters: []Filter{{Column: "element", Op: "=", Value: "TMAX"}, {Column: "data_value", Op: ">", Value: 300.0}, {Column: "year:date", Op: "=", Value: "2023"}}},
		"How cold did it get in Central Park in 2023?": {Table: "ds_weather_central_park", Measures: []Measure{{Name: "low", Measure: "min", Column: "data_value"}}, Limit: 1,
			Filters: []Filter{{Column: "element", Op: "=", Value: "TMIN"}, {Column: "year:date", Op: "=", Value: "2023"}}},
	} {
		c := checkWalk10(t, text, plan)
		if !strings.Contains(strings.Join(c.Notes, " "), "CEAP read the question as the daily") {
			t.Fatalf("%s: %v", text, c.Notes)
		}
	}
	c, err := Check(walk10Scope(), Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "element", Op: "=", Value: "TMAX"}, {Column: "year:date", Op: "=", Value: "2023"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckAskedFilters("How many days in 2023?", &c); err == nil {
		t.Fatal("a series filter that reads no reading passed")
	}
}

func TestWalk11AYearHeldByTheMonthIsDropped(t *testing.T) {
	c := checkWalk10(t, "What was the total quantity sold in November 2011?", Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "invoices", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "month:invoice_date", Op: "=", Value: "2011-11"}, {Column: "year:invoice_date", Op: "=", Value: "2011"}}})
	if len(c.Plan.Filters) != 1 || c.Plan.Filters[0].Column != "month:invoice_date" {
		t.Fatalf("%+v", c.Plan.Filters)
	}
	c = checkWalk10(t, "Invoices in November 2011 or in 2010", Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "invoices", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "month:invoice_date", Op: "=", Value: "2011-11"}, {Column: "year:invoice_date", Op: "=", Value: "2010"}}})
	if len(c.Plan.Filters) != 2 {
		t.Fatalf("another year was dropped: %+v", c.Plan.Filters)
	}
}

func TestWalk11AFalseMissingColumnReasonIsAskedAgain(t *testing.T) {
	s := walk10Scope()
	reason := "The order line table has no customer identifier column listed, so unique customers cannot be counted."
	if got := falseReason(s, "How many different customers placed orders in 2010?", reason); !strings.Contains(got, `"measure":"count"`) || !strings.Contains(got, "ds_online_retail_full") {
		t.Fatalf("%q", got)
	}
	if falseReason(s, "Which customer spent the most?", reason) != "" {
		t.Fatal("a question about one customer was asked again")
	}
	if falseReason(s, "How many different customers placed orders?", "CEAP never answers about one customer.") != "" {
		t.Fatal("a true reason was refused")
	}

	r := newRig(`{"kind":"cannot","reason":"` + reason + `"}`)
	c := &Call{Scope: s, Allowed: []string{"online_retail_full"}, Request: Request{Text: "Unique customers in 2010"}}
	ans, err := r.asker.answerReply(context.Background(), c, "a1", Reply{Kind: ReplyCannot, Reason: reason})
	if err != nil {
		t.Fatal(err)
	}
	if ans.Text != NoSafeQuery || len(r.model.prompts) != 1 || !strings.Contains(r.model.prompts[0], "that reason is false") {
		t.Fatalf("%q %v", ans.Text, r.model.prompts)
	}
}

func TestWalk11AReasonIsCheckedAgainstTheSchema(t *testing.T) {
	s := walk10Scope()
	if got := falseReason(s, "Average invoice size", "There is no invoice column in the order line table."); !strings.Contains(got, "has the column invoice") {
		t.Fatalf("%q", got)
	}
	if got := falseReason(s, "How windy was it in 2023?", "No column holds wind speed, only the date and the element."); got != "" {
		t.Fatalf("a true reason was refused: %q", got)
	}
}

func TestWalk11AReadingCountMixingSeriesIsRefused(t *testing.T) {
	s := walk10Scope()
	c, err := Check(s, Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "observations", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "data_value", Op: ">", Value: 350.0}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckAgainstQuestion("How many observations were above 350?", s, &c); err == nil || !strings.Contains(err.Error(), "filter element") {
		t.Fatalf("%v", err)
	}
}

func TestWalk11AHiddenColumnWithManyValuesIsSomethingToCount(t *testing.T) {
	tbl := Table{Name: "ds_card_history", Rows: 24937300, Columns: []Column{{Name: "user", Type: "bigint", Distinct: 2000, Hidden: true}, {Name: "card", Type: "bigint", Distinct: 9}}}
	if got := distinctNouns(&tbl); len(got) != 1 || got[0] != "users" {
		t.Fatalf("%v", got)
	}
}

func TestWalk11ACountOnlyColumnIsCountedByItsName(t *testing.T) {
	c := checkWalk10(t, "How many different customers placed orders in 2010?", Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "distinct_customers_2010", Measure: "count", Column: "customer_id"}}, Limit: 1,
		Filters: []Filter{{Column: "year:invoice_date", Op: "=", Value: "2010"}}})
	if sql := Render(&c).SQL; !strings.Contains(sql, `COUNT(DISTINCT c."customer_id")`) {
		t.Fatal(sql)
	}
	if _, err := Check(walk10Scope(), Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "lines", Measure: "count"}}, Groups: []string{"customer_id"}, Limit: 10}); err == nil {
		t.Fatal("a group by a count-only column passed")
	}
}

func TestWalk11AComparisonFollowsTheWords(t *testing.T) {
	p := Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "element", Op: "=", Value: "TMAX"}, {Column: "data_value", Op: ">=", Value: 300.0}}}
	c, err := Check(walk10Scope(), p)
	if err != nil {
		t.Fatal(err)
	}
	if err := CheckComparisonWords("Days over 30 degrees max", &c); err == nil {
		t.Fatal(">= passed for over")
	}
	if err := CheckComparisonWords("Days with at least 30 degrees max", &c); err != nil {
		t.Fatal(err)
	}
}

func TestWalk11AGroupHeldToOneValueIsTheTotal(t *testing.T) {
	c, err := Check(walk10Scope(), Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "invoices", Measure: "count"}}, Groups: []string{"month:invoice_date"}, Limit: 10,
		Filters: []Filter{{Column: "month:invoice_date", Op: "between", Value: []any{"2011-11", "2011-11"}}}})
	if err != nil || len(c.Plan.Groups) != 0 {
		t.Fatalf("%v %+v", err, c.Plan.Groups)
	}
	c, err = Check(walk10Scope(), Plan{Table: "ds_online_retail_full", Measures: []Measure{{Name: "invoices", Measure: "count"}}, Groups: []string{"month:invoice_date"}, Limit: 10,
		Filters: []Filter{{Column: "month:invoice_date", Op: "between", Value: []any{"2011-10", "2011-11"}}}})
	if err != nil || len(c.Plan.Groups) != 1 {
		t.Fatalf("%v %+v", err, c.Plan.Groups)
	}
}
