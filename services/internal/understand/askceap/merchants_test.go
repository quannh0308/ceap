package askceap

import (
	"context"
	"strings"
	"testing"
)

func cardCall(text string) *Call {
	s := &Scope{Family: "card_history", Unit: "ops", RuleHash: "r1", DataDate: "2020-03-13", Tables: []Table{{
		Name: "ds_card_history", Dataset: "card_history", Version: 8, Noun: "card payment", Bytes: 1 << 30,
		Columns: []Column{{Name: "mcc", Type: "integer", Distinct: 109}, {Name: "is_fraud", Type: "integer", Distinct: 2, Values: []string{"0", "1"}},
			{Name: "use_chip", Type: "string", Distinct: 3, Values: []string{"Swipe Transaction", "Chip Transaction", "Online Transaction"}}}}}}
	return &Call{Scope: s, Allowed: []string{"card_history"}, Analyse: true, Request: Request{Text: text}}
}

func fraudPlan(codes ...any) Plan {
	p := Plan{Table: "ds_card_history", Measures: []Measure{{Name: "fraud_rate", Measure: "avg", Column: "is_fraud"}}, Limit: 1}
	if len(codes) > 0 {
		p.Filters = []Filter{{Column: "mcc", Op: "in", Value: codes}}
	}
	return p
}

func askCard(t *testing.T, r *rig, text string) Answer {
	t.Helper()
	ans, err := r.asker.Ask(context.Background(), cardCall(text))
	if err != nil {
		t.Fatal(err)
	}
	if ans.State != StateRunning {
		return ans
	}
	done, ok, err := r.asker.Resume(context.Background(), cardCall(""), ans.AskID)
	if err != nil || !ok {
		t.Fatalf("%+v %v", done, err)
	}
	return done
}

func TestTrapMerchantWordsMapThroughTheNamesTheActionsPageUses(t *testing.T) {
	for _, plan := range []Plan{fraudPlan(5942.0, 5994.0), fraudPlan(), fraudPlan(5994.0)} {
		r := newRig(planReply(plan), "The share of {fraud_rate}.")
		r.runner.answers = func(string) [][]string { return [][]string{{"0.39731", "31610"}} }
		ans := askCard(t, r, "What share of payments at book and newspaper sellers were fraud?")
		if ans.State != StateAnswered || !strings.Contains(r.runner.started[0], `c."mcc" = 5192`) {
			t.Fatalf("plan %+v: %+v sql %v", plan, ans, r.runner.started)
		}
		if ans.Phrases["fraud_rate"] != "39.7% (12,559 of 31,610 card payments)" || !strings.Contains(ans.Text, "39.7%") {
			t.Fatalf("phrase %q text %q", ans.Phrases["fraud_rate"], ans.Text)
		}
		if !strings.Contains(ans.ReadAs, "5192 (book, magazine and newspaper sellers)") || !strings.Contains(ans.ReadAs, "share of card payments with fraud") {
			t.Fatalf("read as %q", ans.ReadAs)
		}
		if !strings.Contains(strings.Join(ans.Limits, " "), "merchant code 5192 (book, magazine and newspaper sellers)") {
			t.Fatalf("limits %v", ans.Limits)
		}
		if len(plan.Filters) > 0 && !strings.Contains(strings.Join(ans.Limits, " "), "Not matched: 5942") && !strings.Contains(strings.Join(ans.Limits, " "), "Not matched: 5994") {
			t.Fatalf("the dropped codes are not said: %v", ans.Limits)
		}
	}
}

func TestAMerchantCodeTheQuestionDoesNotNameIsRefused(t *testing.T) {
	r := newRig(planReply(fraudPlan(5945.0)), planReply(fraudPlan(5945.0)))
	ans := askCard(t, r, "What share of payments at toy sellers were fraud?")
	if ans.State != StateCannot || len(r.runner.started) != 0 {
		t.Fatalf("a code from the model's memory ran: %+v", ans)
	}
	r = newRig(planReply(fraudPlan(5945.0)), "{fraud_rate}.")
	r.runner.answers = func(string) [][]string { return [][]string{{"0.01", "4000"}} }
	if ans := askCard(t, r, "What share of mcc 5945 payments were fraud?"); ans.State != StateAnswered {
		t.Fatalf("a code the question writes was refused: %+v", ans)
	}
}

func TestNamedMerchantsMatchPluralsAndSkipGenericWords(t *testing.T) {
	cases := map[string]string{
		"fraud at books sellers":            "5192",
		"how risky are pharmacies":          "5912",
		"fraud share at restaurants":        "5812",
		"how much money moved at the store": "",
	}
	for text, want := range cases {
		if got := strings.Join(namedMerchants(text), ","); got != want {
			t.Fatalf("%q: got %q want %q", text, got, want)
		}
	}
}

func TestASellerKindCEAPDoesNotNameIsDeclinedNotAnsweredOverAll(t *testing.T) {
	r := newRig(planReply(fraudPlan()), planReply(fraudPlan()))
	r.runner.answers = func(string) [][]string { return [][]string{{"0.0042", "24937300"}} }
	if ans := askCard(t, r, "What share of payments at toy sellers were fraud?"); ans.State != StateCannot || len(r.runner.started) != 0 {
		t.Fatalf("the overall rate answered a question about toy sellers: %+v", ans)
	}
}
