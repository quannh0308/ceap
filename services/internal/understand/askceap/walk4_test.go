package askceap

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func finOperationCall(text string) *Call {
	c := finCall(text)
	t := &c.Scope.Tables[0]
	t.ByValue = []string{"operation"}
	t.Columns = append(t.Columns, Column{Name: "band", Words: "value", Type: "string"})
	t.Columns[0].Values = append(t.Columns[0].Values, "operation")
	return c
}

func TestTrapWithdrawalsReadTheOperationNotTheType(t *testing.T) {
	byType := Plan{Table: "ds_fin_trans__cube", Grain: "base", Measures: []Measure{{Name: "withdrawals", Measure: "rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "VYBER"}, {Column: "year", Op: "=", Value: "1997"}}, Limit: 1}
	byOperation := Plan{Table: "ds_fin_trans__cube", Grain: GrainByValue, Measures: []Measure{{Name: "withdrawals", Measure: "rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "operation"}, {Column: "band", Op: "=", Value: "VYBER"}, {Column: "year", Op: "=", Value: "1997"}}, Limit: 1}
	r := newRig(planReply(byType), planReply(byOperation), "There were {withdrawals} in {year_1997}.")
	r.runner.answers = func(sql string) [][]string {
		if strings.Contains(sql, "AS hidden") {
			return [][]string{{"0"}}
		}
		return [][]string{{"118295", "118295"}}
	}
	ans, err := r.asker.Ask(context.Background(), finOperationCall("How many withdrawals were there in 1997?"))
	if err != nil || ans.State != StateAnswered || !strings.Contains(ans.ReadAs, "value is VYBER (cash withdrawal) and column is operation") || ans.Numbers["withdrawals"] != 118295 {
		t.Fatalf("%+v %v", ans, err)
	}
	if !strings.Contains(r.model.prompts[1], "operation column") {
		t.Fatalf("the retry does not name the operation column: %s", r.model.prompts[1])
	}
	c, err := Check(finOperationCall("").Scope, byType)
	if err != nil || CheckAgainstQuestion("How many VYBER transactions in 1997?", finOperationCall("").Scope, &c) != nil {
		t.Fatalf("a question that names the type code VYBER was refused: %v", err)
	}
}

func TestTrapAPlanOnAGrainTheCubeNeverWroteIsRefused(t *testing.T) {
	s := taxiScope()
	s.Tables[0].Grains = []string{"base", "month"}
	_, err := Check(s, Plan{Table: "ds_nyc_yellow__cube", Grain: GrainByValue, Measures: []Measure{{Name: "rides", Measure: "rows"}},
		Filters: []Filter{{Column: "kind", Op: "=", Value: "payment_type"}}, Limit: 1})
	var ref *Refusal
	if !errors.As(err, &ref) || !strings.Contains(ref.Reason, "pick one of base, month") {
		t.Fatalf("%v", err)
	}
	body := PlanPrompt("q", s, nil, nil, "")
	if strings.Contains(body, `"name":"by_value"`) || !strings.Contains(body, `"name":"month"`) {
		t.Fatalf("the prompt offers a grain the cube lacks: %s", body)
	}
}

func TestTrapAnEmptyResultSaysFoundNothingNotTheFloor(t *testing.T) {
	p := Plan{Table: "ds_nyc_yellow__cube", Grain: "month", Measures: []Measure{{Name: "rides", Measure: "rows"}}, Limit: 1}
	for hidden, want := range map[string]string{"0": FoundNothing, "1": "Fewer than 20 rows match this question, and CEAP shows no count under 20, so it shows no number."} {
		r := newRig(planReply(p))
		r.runner.answers = func(sql string) [][]string {
			if strings.Contains(sql, "AS hidden") {
				if !strings.Contains(sql, "r > 0 AND r < 20") {
					t.Fatalf("hidden sql %s", sql)
				}
				return [][]string{{hidden}}
			}
			return nil
		}
		ans, err := r.asker.Ask(context.Background(), call("How many rides?"))
		if err != nil || ans.State != StateCannot || ans.Text != want {
			t.Fatalf("hidden %s: %+v %v", hidden, ans, err)
		}
	}
}

func TestTrapABaseShareCountsItsFilteredRowsAmongAllRows(t *testing.T) {
	s := &Scope{Family: "olist", Unit: "ops", Tables: []Table{{Name: "ds_olist_order_reviews", Dataset: "olist_order_reviews", Version: 1, Noun: "review",
		Columns: []Column{{Name: "review_score", Type: "bigint", Distinct: 5, Values: []string{"1", "2", "3", "4", "5"}}}}}}
	p := Plan{Table: "ds_olist_order_reviews", Measures: []Measure{{Name: "low_share", Measure: "share", Column: "review_score"}},
		Filters: []Filter{{Column: "review_score", Op: "in", Value: []any{1.0, 2.0}}}, Limit: 1}
	c, err := Check(s, p)
	if err != nil {
		t.Fatal(err)
	}
	sql := Render(&c).SQL
	if !strings.Contains(sql, `count_if(c."review_score" IN (1, 2)) AS "low_share__a", COUNT(*) AS "low_share__b"`) || strings.Contains(sql, "WHERE c._dataset_version = 1 AND") {
		t.Fatalf("sql %s", sql)
	}
	if ReadAs(&c) != "the share of reviews where review score is 1 or 2 in review data" {
		t.Fatalf("read as %q", ReadAs(&c))
	}
	g := readRows(&c, [][]string{{"14575", "99224", "99224"}}, 0)
	if len(g) != 1 || g[0].Values[HitsPrefix+"low_share"] != 14575 || g[0].Values["low_share"] < 0.1468 || g[0].Values["low_share"] > 0.1470 {
		t.Fatalf("%+v", g)
	}
	p.Measures = append(p.Measures, Measure{Name: "reviews", Measure: "count"})
	if _, err := Check(s, p); err == nil {
		t.Fatal("a base share with a second measure passed")
	}
}

func TestTrapTheWordsNeverRepeatANounOrSayInternalWords(t *testing.T) {
	ph := Phrases{"rides": "131,131,805 rides"}
	for _, text := range []string{"There were 131,131,805 rides taxi rides in 2016.", "There were 131,131,805 rides with outcome.", "There were 131,131,805 rides filled."} {
		if err := CheckWords(text, "the count of rows", ph, nil, nil, nil); err == nil {
			t.Fatalf("%q passed", text)
		}
	}
	if err := CheckWords("There were 131,131,805 rides in 2016.", "the count of rows, where year is 2016", ph, nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	if LabelWords("isFraud") != "fraud" || LabelWords("is_fraud") != "fraud" || LabelWords("Churn") != "churn" {
		t.Fatal("label words")
	}
}

func TestTrapABaseShareOfAFlagOrOfEveryValueIsRefused(t *testing.T) {
	s := &Scope{Family: "card", Unit: "ops", Tables: []Table{{Name: "ds_card", Dataset: "card", Version: 1, Noun: "payment",
		Columns: []Column{{Name: "is_fraud", Type: "bigint", Distinct: 2, Values: []string{"0", "1"}}, {Name: "use_chip", Type: "string", Distinct: 2, Values: []string{"Chip", "Swipe"}}}}}}
	for col, vals := range map[string][]any{"is_fraud": {0.0, 1.0}, "use_chip": {"Chip", "Swipe"}} {
		_, err := Check(s, Plan{Table: "ds_card", Measures: []Measure{{Name: "x", Measure: "share", Column: col}}, Filters: []Filter{{Column: col, Op: "in", Value: vals}}, Limit: 1})
		var ref *Refusal
		if !errors.As(err, &ref) {
			t.Fatalf("%s: %v", col, err)
		}
	}
	if _, err := Check(s, Plan{Table: "ds_card", Measures: []Measure{{Name: "x", Measure: "share", Column: "use_chip"}}, Filters: []Filter{{Column: "use_chip", Op: "=", Value: "Swipe"}}, Limit: 1}); err != nil {
		t.Fatal(err)
	}
}

func TestTrapOneReadingIsAPlan(t *testing.T) {
	r, err := ParseReply(`{"kind":"readings","readings":[{"table":"t","measures":[{"name":"n","measure":"rows"}],"limit":1}]}`)
	if err != nil || r.Kind != ReplyPlan || r.Plan == nil || r.Plan.Table != "t" {
		t.Fatalf("%+v %v", r, err)
	}
}

func TestTrapASelfCorrectedReplyReadsItsLastObject(t *testing.T) {
	text := `{"kind":"question","questionId":"q1"}

Wait, let me reconsider.

{"kind":"plan","plan":{"table":"t","grain":"month","measures":[{"name":"rides","measure":"rows"}],"limit":1}}`
	r, err := ParseReply(text)
	if err != nil || r.Kind != ReplyPlan || r.Plan.Grain != "month" {
		t.Fatalf("%+v %v", r, err)
	}
}
