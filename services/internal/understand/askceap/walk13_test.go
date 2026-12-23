package askceap

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func walk13Scope() *Scope {
	return &Scope{
		Family: "walk13", Unit: "ops", CubeAt: "2026-12-23T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_readings", Dataset: "readings", Version: 1, Noun: "station reading", Rows: 9000000, PeopleFree: true, MainTime: "obs_day",
				Series: "kind", Reading: "amount",
				Columns: []Column{{Name: "obs_day", Type: "bigint", Time: true, DayNumber: true}, {Name: "kind", Type: "string", Distinct: 3, Values: []string{"RAIN", "HEAT", "WIND"}},
					{Name: "amount", Type: "bigint", Distinct: 900}}},
			{Name: "ds_lines", Dataset: "lines", Version: 2, Noun: "order line", Rows: 500000, MainTime: "sold_at",
				Columns: []Column{{Name: "sold_at", Type: "timestamp", Time: true}, {Name: "qty", Type: "bigint", Distinct: 400}, {Name: "region", Type: "string", Distinct: 3, Values: []string{"North", "South", "East"}},
					{Name: "state", Type: "string", Distinct: 3, Values: []string{"shipped", "canceled", "returned"}}}},
		},
	}
}

func TestWalk13ACountOfTimesOnATableOfReadingsCountsDistinctTimes(t *testing.T) {
	c, err := checkAgainst(walk13Scope(), "How many days in 2023 had more than 25 of rain?", Plan{Table: "ds_readings", Measures: []Measure{{Name: "days", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "kind", Op: "=", Value: "RAIN"}, {Column: "amount", Op: ">", Value: 25.0}, {Column: "year:obs_day", Op: "=", Value: "2023"}}})
	if err != nil {
		t.Fatal(err)
	}
	if m := c.Plan.Measures[0].Measure; m != "distinct:day:obs_day" {
		t.Fatalf("measure %s", m)
	}
	if sql := Render(&c).SQL; !strings.Contains(sql, "COUNT(DISTINCT") {
		t.Fatal(sql)
	}
}

func TestWalk13ARowCountNamedForAnotherThingIsRefusedOnceThenNamedForItsRows(t *testing.T) {
	p := Plan{Table: "ds_lines", Measures: []Measure{{Name: "items", Measure: "count"}}, Limit: 1}
	_, err := checkAgainst(walk13Scope(), "How many items were sold?", p)
	var r *Refusal
	if !errors.As(err, &r) || !r.Unit || !strings.Contains(r.Reason, "one row is one order line, not one item") {
		t.Fatalf("%v", err)
	}
	if _, err := checkAgainst(walk13Scope(), "How many order lines were sold?", Plan{Table: "ds_lines", Measures: []Measure{{Name: "order_lines", Measure: "count"}}, Limit: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := checkAgainst(walk13Scope(), "How many items were sold?", Plan{Table: "ds_lines", Measures: []Measure{{Name: "items", Measure: "sum", Column: "qty"}}, Limit: 1}); err != nil {
		t.Fatalf("a sum of the count column was refused: %v", err)
	}
	if _, err := checkAgainst(walk13Scope(), "How many units were sold in North?", Plan{Table: "ds_lines", Measures: []Measure{{Name: "units", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "region", Op: "=", Value: "North"}}}); !errors.As(err, &r) || !strings.Contains(r.Reason, "as units") {
		t.Fatalf("a row count named for units passed: %v", err)
	}
	if _, err := checkAgainst(walk13Scope(), "How many units were sold in North?", Plan{Table: "ds_lines", Measures: []Measure{{Name: "order_lines", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "region", Op: "=", Value: "North"}}}); !errors.As(err, &r) {
		t.Fatalf("a row count on a table with a counter passed for units: %v", err)
	}
	c, _ := Check(walk13Scope(), p)
	c.unitSeen = true
	if err := CheckAgainstQuestion("How many items were sold?", walk13Scope(), &c); err != nil || c.Plan.Measures[0].Name != "order_lines" {
		t.Fatalf("%v %+v", err, c.Plan.Measures)
	}
	ranked, _ := Check(walk13Scope(), Plan{Table: "ds_lines", Measures: []Measure{{Name: "items", Measure: "count"}}, Groups: []string{"region"},
		Order: []Order{{Column: "items", Desc: true}}, Limit: 1})
	ranked.unitSeen = true
	if err := CheckAgainstQuestion("Which region sold the most items?", walk13Scope(), &ranked); err != nil || ranked.Plan.Order[0].Column != "order_lines" {
		t.Fatalf("the order kept the old measure name: %v %+v", err, ranked.Plan.Order)
	}
}

func TestWalk13ARankedAnswerShowsEveryGroupTiedWithTheLastOne(t *testing.T) {
	c, err := checkAgainst(walk12Scope(), "Which borough has the most locations?", Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "locations", Measure: "count"}},
		Groups: []string{"borough"}, Order: []Order{{Column: "locations", Desc: true}}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	rows := [][]string{{"Queens", "69", "69"}, {"Manhattan", "69", "69"}, {"Brooklyn", "61", "61"}}
	r := &Result{Groups: ReadRows(&c, rows), More: MoreGroups(&c, rows)}
	if len(r.Groups) != 2 || !r.More {
		t.Fatalf("%+v", r)
	}
	ph := BuildPhrases(&c, BuildNumbers(&c, r))
	if got := c.tieText(r, ph); got != "Queens and Manhattan tie, each with 69 locations." {
		t.Fatalf("%q", got)
	}
	even := [][]string{{"a", "1098", "1098"}, {"b", "1098", "1098"}, {"c", "1098", "1098"}}
	r = &Result{Groups: ReadRows(&c, even), More: MoreGroups(&c, even)}
	if got := c.tieText(r, BuildPhrases(&c, BuildNumbers(&c, r))); !strings.HasPrefix(got, "Every borough ties: a, b and c each have 1,098 locations") {
		t.Fatalf("%q", got)
	}
}

func TestWalk13AValueSpelledAnotherWayIsTheStoredValue(t *testing.T) {
	c, err := checkAgainst(walk13Scope(), "How many order lines were cancelled?", Plan{Table: "ds_lines", Measures: []Measure{{Name: "order_lines", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "state", Op: "=", Value: "cancelled"}}})
	if err != nil || c.Plan.Filters[0].Value != "canceled" {
		t.Fatalf("%v %+v", err, c.Plan.Filters)
	}
	if !strings.Contains(strings.Join(c.Notes, " "), `CEAP read "cancelled" as state canceled`) {
		t.Fatalf("%q", c.Notes)
	}
}

func TestWalk13ANegatedWordsForAValueLeaveThatValueOut(t *testing.T) {
	p := Plan{Table: "ds_lines", Measures: []Measure{{Name: "order_lines", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "state", Op: "!=", Value: "shipped", Asked: "left the warehouse"}}}
	c, err := checkAgainst(walk13Scope(), "How many order lines never left the warehouse?", p)
	if err != nil || !strings.Contains(strings.Join(c.Notes, " "), `CEAP read "left the warehouse" as state not shipped`) {
		t.Fatalf("%v %q", err, c.Notes)
	}
	if _, err := checkAgainst(walk13Scope(), "How many order lines left the warehouse?", p); err == nil {
		t.Fatal("a quote passed for a question with no negation")
	}
}

func TestWalk13AByValueShareMovesToABaseShare(t *testing.T) {
	s := taxiScope()
	p := foldByValueToBase(s, Plan{Table: "ds_nyc_yellow__cube", Grain: GrainByValue, Measures: []Measure{{Name: "card_share", Measure: "share:rows/rows"}}, Limit: 1,
		Filters: []Filter{{Column: "kind", Op: "=", Value: "payment_type"}, {Column: "band", Op: "=", Value: "1"}}})
	if p.Table != "ds_nyc_yellow" || p.Measures[0].Measure != "share" || p.Measures[0].Column != "payment_type" || p.Filters[0].Column != "payment_type" {
		t.Fatalf("%+v", p)
	}
}

func TestWalk13ATwoMeasuresThatReadTheSameAreOne(t *testing.T) {
	c, err := Check(walk12Scope(), Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "a", Measure: "count"}, {Name: "b", Measure: "count"}}, Groups: []string{"borough"},
		Order: []Order{{Column: "b", Desc: true}}, Limit: 3})
	if err != nil || len(c.Plan.Measures) != 1 || c.Plan.Order[0].Column != "a" {
		t.Fatalf("%v %+v", err, c.Plan)
	}
}

func TestWalk13AWordingLeftovers(t *testing.T) {
	c, _ := Check(walk12Scope(), Plan{Table: "ds_payments", Measures: []Measure{{Name: "payments", Measure: "count"}}, Groups: []string{"merchant_state"}, Limit: 1})
	c.blank = true
	if got := c.dropRepeatedBlank("362 payments with no value for merchant state had no value for merchant state, which is all."); got != "362 payments with no value for merchant state, which is all." {
		t.Fatalf("%q", got)
	}
	f := Checked{Table: &Table{Noun: "transaction", Outcome: "fraud"}}
	if got := f.countNoun("fraud"); got != "fraud transactions" {
		t.Fatalf("%q", got)
	}
	old := Answer{Limits: []string{`CEAP read "left" as churn true, the outcome this family's label marks.`, "Shows the first 1 groups; more groups exist."}}
	now := &Checked{Notes: []string{`CEAP read "churned" as churn true, the outcome this family's label marks.`}}
	got := reused(old, "a2", false, &Call{}, now)
	if strings.Contains(strings.Join(got.Limits, " "), `"left"`) || !strings.Contains(strings.Join(got.Limits, " "), `"churned"`) {
		t.Fatalf("%q", got.Limits)
	}
}

func TestWalk13ACountUnitRefusalNeverCostsAnAnswer(t *testing.T) {
	first := Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "fares", Measure: "rows"}}, Limit: 1}
	r := newRig(planReply(first), `{"kind":"cannot","reason":"no column counts fares"}`, "There were {rides}.")
	ans, err := r.asker.Ask(context.Background(), call("How many fares were there?"))
	if err != nil || ans.State != StateAnswered || !strings.Contains(ans.Text, "not fares") {
		t.Fatalf("%v %+v", err, ans)
	}
}

func TestWalk13AOneReadingLeftIsNeverRefusedForItsCountUnit(t *testing.T) {
	grouped := Plan{Table: "ds_nyc_yellow__cube", Grain: "place_band", Join: JoinZones, Measures: []Measure{{Name: "fares", Measure: "rows"}}, Groups: []string{"zones.borough"},
		Order: []Order{{Column: "fares", Desc: true}}, Limit: 3}
	total := Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "all_fares", Measure: "rows"}}, Limit: 1}
	body, _ := json.Marshal(Reply{Kind: ReplyReadings, Readings: []Plan{grouped, total}})
	r := newRig(string(body), "{rides_manhattan}.")
	ans, err := r.asker.Ask(context.Background(), call("Top boroughs by fares plus the total"))
	if err != nil || ans.State == StateCannot && strings.Contains(ans.Text, "counts the rows") {
		t.Fatalf("%v %+v", err, ans)
	}
}
