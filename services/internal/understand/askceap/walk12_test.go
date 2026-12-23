package askceap

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func walk12Scope() *Scope {
	return &Scope{
		Family: "walk12", Unit: "ops", CubeAt: "2026-12-22T00:00:00Z", RuleHash: "r1", Fingerprint: "f1",
		Tables: []Table{
			{Name: "ds_tlc_zones", Dataset: "tlc_zones", Version: 5, Noun: "location", Rows: 265, PeopleFree: true,
				Columns: []Column{{Name: "borough", Type: "string", Distinct: 7, Values: []string{"Manhattan", "Brooklyn", "Queens", "Bronx", "Staten Island", "EWR", "Unknown"}},
					{Name: "service_zone", Words: "service zone", Type: "string", Distinct: 5, Values: []string{"Boro Zone", "Yellow Zone", "Airports", "EWR", "N/A"}},
					{Name: "zone", Type: "string", Distinct: 261}}},
			{Name: "ds_churners", Dataset: "churners", Version: 1, Noun: "customer", Rows: 7043, Label: "churn", Positive: "true",
				Columns: []Column{{Name: "internet_service", Words: "internet service", Type: "string", Distinct: 3, Values: []string{"Fiber optic", "DSL", "No"}},
					{Name: "churn", Type: "boolean", Distinct: 2, Values: []string{"false", "true"}},
					{Name: "plan_tier", Type: "string", Distinct: 4, Values: []string{"Basic", "Plus", "Premium"}}}, Rare: map[string][]string{"plan_tier": {"Founders"}}},
			{Name: "ds_payments", Dataset: "payments", Version: 2, Noun: "card payment", Rows: 24000000,
				Columns: []Column{{Name: "merchant_state", Words: "merchant state", Type: "string", Distinct: 200}, {Name: "mcc", Type: "bigint", Distinct: 109},
					{Name: "is_fraud", Type: "bigint", Distinct: 2, Values: []string{"0", "1"}}}},
		},
	}
}

func checkAgainst(s *Scope, text string, p Plan) (Checked, error) {
	c, err := Check(s, p)
	if err != nil {
		return c, err
	}
	err = CheckAgainstQuestion(text, s, &c)
	return c, err
}

func TestWalk12AFilterThatLetsInUnnamedValuesIsRefused(t *testing.T) {
	broad := Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "locations", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "service_zone", Op: "!=", Value: "Boro Zone"}, {Column: "service_zone", Op: "!=", Value: "Yellow Zone"}}}
	for _, text := range []string{"How many airports zones are there?", "How many airport zones are there?", "Count the zones that are airports"} {
		_, err := checkAgainst(walk12Scope(), text, broad)
		var r *Refusal
		if !errors.As(err, &r) || !r.Record || !strings.Contains(r.Reason, "filter service_zone = Airports") {
			t.Fatalf("%s: %v", text, err)
		}
	}
	if _, err := checkAgainst(walk12Scope(), "How many zones are not Boro Zone or Yellow Zone?", broad); err != nil {
		t.Fatalf("a question that asks to leave values out was refused: %v", err)
	}
	named := Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "zones", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "service_zone", Op: "=", Value: "Airports"}}}
	if _, err := checkAgainst(walk12Scope(), "How many airport zones are there?", named); err != nil {
		t.Fatal(err)
	}
}

func TestWalk12AValueWordSharedByOtherValuesNamesNone(t *testing.T) {
	others := []string{"Boro Zone", "Yellow Zone", "Airports"}
	if namesValueAmong("how many zones are there?", "Boro Zone", others) {
		t.Fatal("zones named Boro Zone")
	}
	if !namesValueAmong("how many boro zones?", "Boro Zone", others) || !namesValueAmong("airport zones", "Airports", others) {
		t.Fatal("a value's own word did not name it")
	}
	_, err := checkAgainst(walk12Scope(), "How many zones are there?", Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "zones", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "service_zone", Op: "=", Value: "Boro Zone"}}})
	if err == nil {
		t.Fatal("a filter on Boro Zone passed for a question about all zones")
	}
}

func TestWalk12ARareValueTheQuestionNamesMustBeFiltered(t *testing.T) {
	_, err := checkAgainst(walk12Scope(), "How many founders customers churned?", Plan{Table: "ds_churners", Measures: []Measure{{Name: "customers", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "churn", Op: "=", Value: true}}})
	if err == nil || !strings.Contains(err.Error(), "Founders") {
		t.Fatalf("%v", err)
	}
}

func TestWalk12AOutcomeWordComesFromTheLabel(t *testing.T) {
	plan := func(asked string) Plan {
		return Plan{Table: "ds_churners", Measures: []Measure{{Name: "customers", Measure: "count"}}, Limit: 1,
			Filters: []Filter{{Column: "internet_service", Op: "=", Value: "Fiber optic"}, {Column: "churn", Op: "=", Value: "true", Asked: asked}}}
	}
	for text, asked := range map[string]string{"How many customers with fiber optic internet left?": "left", "Fiber optic customers who cancelled": "cancelled", "How many fiber optic users quit?": "quit"} {
		c, err := checkAgainst(walk12Scope(), text, plan(asked))
		if err != nil || !strings.Contains(strings.Join(c.Notes, " "), `"`+asked+`" as churn true`) {
			t.Fatalf("%s: %v %v", text, err, c.Notes)
		}
	}
	if _, err := checkAgainst(walk12Scope(), "How many customers with fiber optic internet left?", plan("")); err == nil {
		t.Fatal("a label filter with no quoted word passed")
	}
	if _, err := checkAgainst(walk12Scope(), "How many fiber optic customers are there?", plan("left")); err == nil {
		t.Fatal("a label filter whose word the question does not hold passed")
	}
}

func TestWalk12ASellerWordOfAColumnNamesTheColumn(t *testing.T) {
	p := Plan{Table: "ds_payments", Measures: []Measure{{Name: "payments", Measure: "count"}}, Groups: []string{"merchant_state"}, Order: []Order{{Column: "payments", Desc: true}}, Limit: 1}
	if _, err := checkAgainst(walk12Scope(), "Which merchant state had the most payments?", p); err != nil {
		t.Fatal(err)
	}
	if _, err := checkAgainst(walk12Scope(), "How many payments at toy merchants?", Plan{Table: "ds_payments", Measures: []Measure{{Name: "payments", Measure: "count"}}, Limit: 1}); err == nil {
		t.Fatal("a seller kind no merchant name holds passed")
	}
}

func TestWalk12ATopGroupThatIsBlankShowsTheNextAndNamesIt(t *testing.T) {
	c, err := checkAgainst(walk12Scope(), "Which merchant state had the most payments?", Plan{Table: "ds_payments", Measures: []Measure{{Name: "payments", Measure: "count"}},
		Groups: []string{"merchant_state"}, Order: []Order{{Column: "payments", Desc: true}}, Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(Render(&c).SQL, "LIMIT 100") {
		t.Fatal(Render(&c).SQL)
	}
	rows := [][]string{{"", "2905125", "2905125"}, {"CA", "2603332", "2603332"}, {"TX", "1800000", "1800000"}}
	r := &Result{Groups: ReadRows(&c, rows), More: MoreGroups(&c, rows), Total: &Group{Values: map[string]float64{"payments": 24000000}}}
	if len(r.Groups) != 2 || !r.More {
		t.Fatalf("%+v", r)
	}
	p := BuildPhrases(&c, BuildNumbers(&c, r))
	got := FillCode(DefaultText(&c, r), p)
	if !strings.Contains(got, "2,905,125 payments with no value for merchant state.") || !strings.Contains(got, "CA: 2,603,332 payments.") {
		t.Fatalf("%q", got)
	}
}

func TestWalk12ACountsUseTheTableNounAndNoDecimals(t *testing.T) {
	s := walk12Scope()
	s.Tables[1].Columns = append(s.Tables[1].Columns, Column{Name: "churned", Type: "bigint", Distinct: 2, Values: []string{"0", "1"}})
	c, err := checkAgainst(s, "How many customers have churned in total?", Plan{Table: "ds_churners", Measures: []Measure{{Name: "churned_customers", Measure: "sum", Column: "churned"}},
		Filters: []Filter{{Column: "churned", Op: "=", Value: 1.0}}, Limit: 1})
	if err != nil || c.Plan.Measures[0].Measure != "count" {
		t.Fatalf("%+v %v", c.Plan, err)
	}
	r := &Result{Groups: []Group{{Values: map[string]float64{"churned_customers": 400}, Rows: 400}}}
	if got := BuildPhrases(&c, BuildNumbers(&c, r))["churned_customers"]; got != "400 churned customers" {
		t.Fatalf("%q", got)
	}
	if got := oneOf("taxi trips", 1); got != "taxi trip" {
		t.Fatalf("%q", got)
	}
	for name, want := range map[string]string{"fraud_count": "fraud", "days_over_30c": "days", "rides_in_2016": "rides", "days_with_rain": "days with rain", "count_of_trips": "trips", "people": "people"} {
		if got, _ := countedThing(name); got != want {
			t.Fatalf("%s: %q", name, got)
		}
	}
	c.Plan.Measures[0].Name = "fraud_count"
	if got := c.countNoun("fraud_count"); got != "fraud customers" {
		t.Fatalf("%q", got)
	}
}

func TestWalk12ASelfCheckRecordsTheRefusedPlan(t *testing.T) {
	broad := Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "locations", Measure: "count"}}, Limit: 1,
		Filters: []Filter{{Column: "service_zone", Op: "!=", Value: "Boro Zone"}, {Column: "service_zone", Op: "!=", Value: "Yellow Zone"}}}
	named := Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "zones", Measure: "count"}}, Limit: 1, Filters: []Filter{{Column: "service_zone", Op: "=", Value: "Airports"}}}
	r := newRig(planReply(broad), planReply(named), "There were {zones}.")
	r.runner.answers = func(sql string) [][]string {
		if strings.Contains(sql, "AS hidden") {
			return [][]string{{"0"}}
		}
		return [][]string{{"2", "2"}}
	}
	call := &Call{Scope: walk12Scope(), Allowed: []string{"tlc_zones"}, Analyse: true, Request: Request{Text: "How many airports zones are there?"}}
	ans, err := r.asker.Ask(context.Background(), call)
	if err == nil && ans.State == StateRunning {
		ans, _, err = r.asker.Resume(context.Background(), call, ans.AskID)
	}
	if err != nil || ans.State != StateAnswered || ans.Numbers["zones"] != 2 {
		t.Fatalf("%+v %v", ans, err)
	}
	if !strings.Contains(strings.Join(ans.Limits, " "), "CEAP's check refused the first plan") || !strings.Contains(r.model.prompts[1], "filter service_zone = Airports") {
		t.Fatalf("%v", ans.Limits)
	}
}

func TestWalk12ARankedTopGroupsMayReadAColumnWithManyValues(t *testing.T) {
	s := walk12Scope()
	s.Tables[2].Columns = append(s.Tables[2].Columns, Column{Name: "merchant_city", Words: "merchant city", Type: "string", Distinct: 13519})
	ranked := Plan{Table: "ds_payments", Measures: []Measure{{Name: "payments", Measure: "count"}}, Groups: []string{"merchant_city"}, Order: []Order{{Column: "payments", Desc: true}}, Limit: 1}
	if _, err := checkAgainst(s, "Which merchant city had the most payments?", ranked); err != nil {
		t.Fatal(err)
	}
	ranked.Order = nil
	ranked.Limit = 100
	if _, err := Check(s, ranked); err == nil {
		t.Fatal("a plan that reads every one of 13,519 groups passed")
	}
}

func TestWalk12AValueWithNoWordIsNamedOnlyAsWritten(t *testing.T) {
	p := Plan{Table: "ds_tlc_zones", Measures: []Measure{{Name: "zones", Measure: "count"}}, Limit: 1, Filters: []Filter{{Column: "service_zone", Op: "=", Value: "N/A"}}}
	if _, err := checkAgainst(walk12Scope(), "How many special zones are there?", p); err == nil {
		t.Fatal("N/A passed for special zones")
	}
	if _, err := checkAgainst(walk12Scope(), "How many zones have service zone N/A?", p); err != nil {
		t.Fatal(err)
	}
	stayed := Plan{Table: "ds_churners", Measures: []Measure{{Name: "customers", Measure: "count"}}, Limit: 1, Filters: []Filter{{Column: "churn", Op: "=", Value: "false", Asked: "stayed"}}}
	if _, err := checkAgainst(walk12Scope(), "How many customers stayed?", stayed); err != nil {
		t.Fatal(err)
	}
}

func TestWalk12AShareOfOneValueReadsAsTheGroupShare(t *testing.T) {
	s := &Scope{Family: "logs", Unit: "ops", Tables: []Table{{Name: "ds_logs__cube", Dataset: "logs", Version: 1, Cube: true, Shape: "log", Noun: "log line",
		Columns: []Column{{Name: "kind", Words: "level", Type: "string", Values: []string{"INFO", "WARN"}}, {Name: "hour", Type: "string"}}}}}
	c, err := checkAgainst(s, "What share of log lines are WARN?", Plan{Table: "ds_logs__cube", Grain: "hour_level", Measures: []Measure{{Name: "warn_share", Measure: "share:rows/rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "WARN"}}, Limit: 1})
	if err != nil || len(c.Plan.Groups) != 1 || c.Plan.Groups[0] != "kind" || len(c.Plan.Filters) != 0 || c.Plan.Measures[0].Measure != "rows" {
		t.Fatalf("%+v %v", c.Plan, err)
	}
}

func TestWalk12AReadingThatIsAnotherReadingsTotalIsDropped(t *testing.T) {
	grouped := Plan{Table: "t", Measures: []Measure{{Name: "subscribers", Measure: "count"}}, Groups: []string{"payment_method"}, Limit: 4}
	total := Plan{Table: "t", Measures: []Measure{{Name: "subscribers", Measure: "count"}}, Limit: 1}
	other := Plan{Table: "t", Measures: []Measure{{Name: "mean_tenure", Measure: "avg", Column: "tenure"}}, Limit: 1}
	if got := dropTotals([]Reading{{ReadAs: "by method", Plan: grouped}, {ReadAs: "all", Plan: total}}); len(got) != 1 || len(got[0].Plan.Groups) != 1 {
		t.Fatalf("%+v", got)
	}
	if got := dropTotals([]Reading{{ReadAs: "by method", Plan: grouped}, {ReadAs: "mean tenure", Plan: other}}); len(got) != 2 {
		t.Fatalf("%+v", got)
	}
}

func TestWalk12AReadingsThatReadTheSameAreOne(t *testing.T) {
	a := Reading{ReadAs: "the count of rows in log data, by level", Plan: Plan{Table: "c", Grain: "template", Groups: []string{"kind"}}}
	b := Reading{ReadAs: "the count of rows in log data, by level", Plan: Plan{Table: "c", Grain: "hour_level", Groups: []string{"kind"}}}
	if got := dropTotals([]Reading{a, b}); len(got) != 1 || got[0].Plan.Grain != "template" {
		t.Fatalf("%+v", got)
	}
}
