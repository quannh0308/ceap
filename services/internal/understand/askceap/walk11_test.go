package askceap

import (
	"context"
	"strings"
	"testing"
)

func TestWalk11ADailyHighOrLowIsNamedWithoutItsElementWords(t *testing.T) {
	for text, element := range map[string]string{
		"Days over 30 degrees max in Central Park in 2023": "TMAX",
		"How cold did it get in Central Park in 2023?":     "TMIN",
		"How hot did it get in Central Park in 2023?":      "TMAX",
	} {
		filters := []Filter{{Column: "element", Op: "=", Value: element}, {Column: "year:date", Op: "=", Value: "2023"}}
		if strings.Contains(text, "30") {
			filters = append(filters, Filter{Column: "data_value", Op: ">", Value: 300.0})
		}
		c := checkWalk10(t, text, Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1, Filters: filters})
		if !strings.Contains(strings.Join(c.Notes, " "), "as element "+element) {
			t.Fatalf("%s: %v", text, c.Notes)
		}
	}
	for _, text := range []string{"Days over 30 degrees in Central Park in 2023", "How many days had high rain in 2023?"} {
		c, err := Check(walk10Scope(), Plan{Table: "ds_weather_central_park", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
			Filters: []Filter{{Column: "element", Op: "=", Value: "TMAX"}}})
		if err != nil {
			t.Fatal(err)
		}
		if err := CheckAskedFilters(text, &c); err == nil {
			t.Fatalf("%s read as TMAX", text)
		}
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
	if got := countedNoun(s, "How many different customers placed orders in 2010?", reason); !strings.Contains(got, `"measure":"count"`) || !strings.Contains(got, "ds_online_retail_full") {
		t.Fatalf("%q", got)
	}
	if countedNoun(s, "Which customer spent the most?", reason) != "" {
		t.Fatal("a question about one customer was asked again")
	}
	if countedNoun(s, "How many different customers placed orders?", "CEAP never answers about one customer.") != "" {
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
