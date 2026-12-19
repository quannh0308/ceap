package program

import (
	"math"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

const validGapsSQL = "SELECT stock_code AS subject, 'description' AS field, FALSE AS discontinued FROM {{dataset}}"

func validBundle(t *testing.T) Bundle {
	t.Helper()
	b, problems := ParseBundle([]byte(catalogFillYAML), []byte(validGapsSQL))
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	return b
}

func TestHasExecutor(t *testing.T) {
	if !HasExecutor("auto_fill") || !HasExecutor("ask") || !HasExecutor("hold") || !HasExecutor("fix") || HasExecutor("ticket") {
		t.Fatal("ask, auto_fill, fix and hold have an executor, ticket does not")
	}
	kinds := KindsWithExecutor()
	kinds[0] = "changed"
	if !HasExecutor("auto_fill") {
		t.Fatal("KindsWithExecutor must return a copy")
	}
}

func TestValidateRulesAcceptsTheCatalogFillExample(t *testing.T) {
	problems, warnings := ValidateRules(validBundle(t))
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	if len(warnings) > 0 {
		t.Fatalf("warnings = %v", warnings)
	}
}

type ruleCase struct {
	name   string
	change func(*Spec)
	want   Problem
}

func listRuleCases() []ruleCase {
	low, high := -0.1, 1.5
	return []ruleCase{
		{"program name", func(s *Spec) { s.Program = "Catalog" }, Problem{"program", "must match " + ProgramRule}},
		{"short name", func(s *Spec) { s.Program = "ab" }, Problem{"program", "must match " + ProgramRule}},
		{"dataset id", func(s *Spec) { s.Dataset = "" }, Problem{"dataset", "must match ^[a-z][a-z0-9_]{1,39}$"}},
		{"gaps file", func(s *Spec) { s.Gaps = "../x.sql" }, Problem{"gaps", "must name a .sql file that matches " + GapsFileRule}},
		{"subject", func(s *Spec) { s.Subject = "" }, Problem{"subject", "is required"}},
		{"cooldown", func(s *Spec) { s.Eligibility.CooldownDays = -1 }, Problem{"eligibility.cooldown_days", "must be 0 or more"}},
		{"choose", func(s *Spec) { s.Choose = "random" }, Problem{"choose", "must be one of best_value_minus_cost"}},
		{"no actions", func(s *Spec) { s.Actions = nil }, Problem{"actions", "must list at least one action"}},
		{"duplicate action", func(s *Spec) { s.Actions = append(s.Actions, s.Actions[1]) }, Problem{"actions", "actions[2] repeats the kind and method of actions[1]"}},
		{"kind", func(s *Spec) { s.Actions[0].Kind = "email" }, Problem{"actions[0].kind", "must be one of ask, auto_fill, enrich, fix, hold, route, hand_off, guidance, price_test"}},
		{"method", func(s *Spec) { s.Actions[0].Method = "" }, Problem{"actions[0].method", "must be one of lookup_same_key"}},
		{"confidence low", func(s *Spec) { s.Actions[0].MinConfidence = &low }, Problem{"actions[0].min_confidence", "must be between 0 and 1"}},
		{"confidence high", func(s *Spec) { s.Actions[0].MinConfidence = &high }, Problem{"actions[0].min_confidence", "must be between 0 and 1"}},
		{"who", func(s *Spec) { s.Actions[1].Who = "" }, Problem{"actions[1].who", "is required for an ask action"}},
		{"channel", func(s *Spec) { s.Actions[1].Channel = "fax" }, Problem{"actions[1].channel", "must be one of email, sms, push, webhook"}},
		{"cost low", func(s *Spec) { s.Actions[0].Cost = &low }, Problem{"actions[0].cost", "must be between 0 and 1"}},
		{"cost high", func(s *Spec) { s.Actions[1].Cost = &high }, Problem{"actions[1].cost", "must be between 0 and 1"}},
		{"response low", func(s *Spec) { s.Actions[1].ExpectedResponse = &low }, Problem{"actions[1].expected_response", "must be between 0 and 1"}},
		{"response nan", func(s *Spec) { n := math.NaN(); s.Actions[1].ExpectedResponse = &n }, Problem{"actions[1].expected_response", "must be between 0 and 1"}},
		{"holdout low", func(s *Spec) { s.Holdout = 0 }, Problem{"holdout", "must be between 0.01 and 0.5"}},
		{"holdout high", func(s *Spec) { s.Holdout = 0.6 }, Problem{"holdout", "must be between 0.01 and 0.5"}},
		{"priority", func(s *Spec) { s.Arbitration.Priority = 101 }, Problem{"arbitration.priority", "must be between 0 and 100"}},
		{"negative priority", func(s *Spec) { s.Arbitration.Priority = -1 }, Problem{"arbitration.priority", "must be between 0 and 100"}},
		{"budget key", func(s *Spec) { s.Arbitration.Budget["emails"] = 1 }, Problem{"arbitration.budget.emails", "is not a budget key; use one of asks_per_owner_per_day, asks_per_person_per_day, api_spend_usd_per_day, holds_per_day, job_reruns_concurrent, job_reruns_per_day"}},
		{"budget value", func(s *Spec) { s.Arbitration.Budget["asks_per_owner_per_day"] = 0 }, Problem{"arbitration.budget.asks_per_owner_per_day", "must be a positive number"}},
		{"budget nan", func(s *Spec) { s.Arbitration.Budget["asks_per_owner_per_day"] = math.NaN() }, Problem{"arbitration.budget.asks_per_owner_per_day", "must be a positive number"}},
		{"success", func(s *Spec) { s.Success = "clicks" }, Problem{"success", "must be one of description_present_and_correct, answered, loss_vs_holdout, time_to_fix, outcome_query"}},
		{"rank", func(s *Spec) { s.Rank = &Rank{} }, Problem{"rank.model", "is required when rank is set"}},
		{"serving", func(s *Spec) { s.Rank = &Rank{Model: "m", Serving: "stream"} }, Problem{"rank.serving", "must be batch or online"}},
	}
}

func TestValidateRulesReportsEachRule(t *testing.T) {
	for _, tt := range listRuleCases() {
		t.Run(tt.name, func(t *testing.T) {
			b := validBundle(t)
			tt.change(&b.Spec)
			problems, _ := ValidateRules(b)
			if diff := cmp.Diff([]Problem{tt.want}, problems); diff != "" {
				t.Fatalf("problems mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestValidateRulesRejectsAnUnknownKind(t *testing.T) {
	b := validBundle(t)
	b.Spec.Actions = []Action{{Kind: "teleport"}}
	problems, _ := ValidateRules(b)
	if len(problems) != 1 || problems[0].Path != "actions[0].kind" {
		t.Fatalf("problems = %v", problems)
	}
}

func TestAnEnrichActionNeedsAnAppMethodAndADailySpendCap(t *testing.T) {
	b := validBundle(t)
	k, c := 30, 1.5
	b.Spec.Actions = []Action{{Kind: "enrich"}, {Kind: "enrich", Method: "app:rag-enrich/grounded", TopK: &k, MinConfidence: &c}}
	problems, _ := ValidateRules(b)
	var paths []string
	for _, p := range problems {
		paths = append(paths, p.Path)
	}
	want := []string{"actions[0].method", "actions[1].min_confidence", "actions[1].top_k", "arbitration.budget.api_spend_usd_per_day"}
	if diff := cmp.Diff(want, paths); diff != "" {
		t.Fatalf("paths (-want +got):\n%s", diff)
	}
	b.Spec.Actions = []Action{{Kind: "enrich", Method: "app:rag-enrich/grounded"}}
	b.Spec.Arbitration.Budget = map[string]float64{"api_spend_usd_per_day": 2}
	if problems, warnings := ValidateRules(b); len(problems) != 0 || len(warnings) != 0 || !HasExecutor("enrich") || CostOf(b.Spec.Actions[0]) != 0.02 {
		t.Fatalf("problems %v warnings %v", problems, warnings)
	}
}

func TestValidateRulesSortsProblemsByPath(t *testing.T) {
	b := validBundle(t)
	b.Spec.Success, b.Spec.Program, b.Spec.Holdout, b.Spec.Actions[1].Channel = "x", "X", 1, "x"
	problems, _ := ValidateRules(b)
	var paths []string
	for _, p := range problems {
		paths = append(paths, p.Path)
	}
	want := []string{"actions[1].channel", "holdout", "program", "success"}
	if diff := cmp.Diff(want, paths); diff != "" {
		t.Fatalf("paths mismatch (-want +got):\n%s", diff)
	}
}

func drawAnySpec(t *rapid.T) Spec {
	s := drawValidSpec(t)
	s.Program = rapid.StringMatching(`[A-Za-z0-9-]{0,8}`).Draw(t, "program")
	s.Holdout = rapid.Float64Range(-1, 1).Draw(t, "holdout")
	s.Arbitration.Priority = rapid.IntRange(-10, 120).Draw(t, "priority")
	s.Success = rapid.SampledFrom(append([]string{"x"}, SuccessMetrics...)).Draw(t, "success")
	for i := range s.Actions {
		s.Actions[i].Channel = rapid.SampledFrom(append([]string{"fax", ""}, AskChannels...)).Draw(t, "channel")
	}
	s.Arbitration.Budget[rapid.StringMatching(`[a-z]{1,4}`).Draw(t, "budgetKey")] = rapid.Float64Range(-5, 5).Draw(t, "budgetValue")
	return s
}

func TestValidateRulesAcceptsGeneratedValidSpecs(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		if problems, _ := ValidateRules(Bundle{Spec: drawValidSpec(t), GapsSQL: validGapsSQL}); len(problems) > 0 {
			t.Fatalf("problems = %v", problems)
		}
	})
}

func TestValidateRulesIsDeterministic(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		b := Bundle{Spec: drawAnySpec(t), GapsSQL: validGapsSQL}
		first, firstWarnings := ValidateRules(b)
		for range 3 {
			again, againWarnings := ValidateRules(b)
			if diff := cmp.Diff(first, again); diff != "" {
				t.Fatalf("problems changed between calls:\n%s", diff)
			}
			if diff := cmp.Diff(firstWarnings, againWarnings); diff != "" {
				t.Fatalf("warnings changed between calls:\n%s", diff)
			}
		}
	})
}

func TestActionDefaults(t *testing.T) {
	half := 0.5
	cases := []struct {
		name           string
		action         Action
		cost, response float64
	}{
		{"auto_fill default", Action{Kind: "auto_fill"}, 0.01, DefaultExpectedResponse},
		{"ask default", Action{Kind: "ask"}, 0.1, DefaultExpectedResponse},
		{"other kind", Action{Kind: "hold"}, DefaultCost, DefaultExpectedResponse},
		{"set values", Action{Kind: "ask", Cost: &half, ExpectedResponse: &half}, 0.5, 0.5},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := CostOf(c.action); got != c.cost {
				t.Fatalf("CostOf = %v, want %v", got, c.cost)
			}
			if got := ExpectedResponseOf(c.action); got != c.response {
				t.Fatalf("ExpectedResponseOf = %v, want %v", got, c.response)
			}
		})
	}
}
