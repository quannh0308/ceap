package askceap

import (
	"strings"
	"testing"
)

func TestWalk7AGHCNTemperatureIsWrittenInDegrees(t *testing.T) {
	c := Checked{Table: &Table{Columns: []Column{{Name: "date", Type: "bigint", Time: true}, {Name: "element", Type: "string"}, {Name: "data_value", Type: "bigint"}}},
		Plan: Plan{Measures: []Measure{{Name: "highest_max_temp", Measure: "max", Column: "data_value"}},
			Filters: []Filter{{Column: "date", Op: "between", Value: []any{20230101.0, 20231231.0}}, {Column: "element", Op: "=", Value: "TMAX"}}}}
	if got := c.phraseOf("highest_max_temp", 339, Numbers{}); got != "33.9 °C (stored as 339 tenths of a degree)" {
		t.Fatal(got)
	}
	if got := c.phraseOf("date_20230101", 20230101, Numbers{}); got != "1 Jan 2023" {
		t.Fatal(got)
	}
	c.Plan.Filters[1].Value = "WT01"
	if got := c.phraseOf("highest_max_temp", 339, Numbers{}); got != "339.00" {
		t.Fatalf("a value kept in its own unit was changed: %s", got)
	}
}

func TestWalk7AGroupShareSaysTheGroupsOwnCount(t *testing.T) {
	c := Checked{Table: &Table{}, Plan: Plan{Measures: []Measure{{Name: "invoices", Measure: "distinct:invoice"}}, Groups: []string{"country"}, Limit: 1}}
	n := Numbers{"invoices_united_kingdom": 49103, "total_invoices": 53623, "share_invoices_united_kingdom": 49103.0 / 53623}
	if got := c.phraseOf("share_invoices_united_kingdom", n["share_invoices_united_kingdom"], n); got != "91.6% (49,103 of 53,623 invoices)" {
		t.Fatal(got)
	}
	p := BuildPhrases(&c, n)
	groups := []Group{{Keys: []string{"United Kingdom"}}}
	if err := c.checkLeadNumbers("The United Kingdom accounted for "+p["share_invoices_united_kingdom"]+".", p, groups); err != nil {
		t.Fatal(err)
	}
	if err := c.checkLeadNumbers("The United Kingdom accounted for 91.6% of the total of "+p["total_invoices"]+".", p, groups); err == nil {
		t.Fatal("a top answer without the group's own count passed")
	}
}

func TestWalk7AShareUnderCleanRulesSaysTheRowItLeavesOut(t *testing.T) {
	c := Checked{Table: &Table{Noun: "card payments", Rules: "x", Columns: []Column{{Name: "is_fraud", Type: "bigint", Distinct: 2, Values: []string{"0", "1"}}}},
		Plan: Plan{Measures: []Measure{{Name: "fraud_share", Measure: "avg", Column: "is_fraud"}}, Limit: 1}}
	if !strings.Contains(Render(&c).Kept, "AS left_out") {
		t.Fatal("a share under clean rules does not count what they leave out")
	}
	n := Numbers{"fraud_share": 12559.0 / 31609, HitsPrefix + "fraud_share": 12559, BasePrefix + "fraud_share": 31609, LeftOutName: 1}
	if got := c.phraseOf("fraud_share", n["fraud_share"], n); got != "39.7% (12,559 of 31,609 card payments) after the clean rules (1 card payment left out)" {
		t.Fatal(got)
	}
}
