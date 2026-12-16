package check

import (
	"errors"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

var retailColumns = []string{"invoice", "stock_code", "quantity", "price", "country"}

func TestValidateProposalsKeepsValidRulesAndDropsTheRest(t *testing.T) {
	in := []Proposal{
		{Kind: "expected", Column: "quantity", Rule: "quantity < 0 AND invoice LIKE 'C%'", Explain: "Cancellations."},
		{Kind: "rule", Column: "stock_code", Rule: "regexp_like(stock_code, '^[0-9]{5}[A-Z]?$')", Explain: "Five digits."},
		{Kind: "rule", Column: "price", Rule: "price >= (SELECT max(price) FROM other)", Explain: "x"},
		{Kind: "rule", Column: "nope", Rule: "price > 0", Explain: "x"},
		{Kind: "fix", Column: "price", Rule: "price > 0", Explain: "x"},
		{Kind: "rule", Column: "price", Rule: "price > 0", Explain: ""},
		{Kind: "expected", Column: "quantity", Rule: "quantity < 0  and invoice like 'C%'", Explain: "Duplicate."},
	}
	kept, dropped := ValidateProposals(in, retailColumns)
	if len(kept) != 2 || len(dropped) != 4 {
		t.Fatalf("kept %d dropped %d: %v", len(kept), len(dropped), dropped)
	}
	if kept[0].Status != StatusProposed || kept[0].Source != SourceProposed || !strings.HasPrefix(kept[0].ID, "proposed:") {
		t.Fatalf("kept[0] = %+v", kept[0])
	}
}

func TestValidateProposalsKeepsAtMostTen(t *testing.T) {
	var in []Proposal
	for i := range 15 {
		in = append(in, Proposal{Kind: "rule", Column: "price", Rule: "price > " + strings.Repeat("1", i+1), Explain: "x"})
	}
	if kept, _ := ValidateProposals(in, retailColumns); len(kept) != MaxProposed {
		t.Fatalf("kept %d", len(kept))
	}
}

func TestReviewCheck(t *testing.T) {
	c := Check{ID: "p", Kind: KindRule, Column: "price", Rule: "price > 0", Status: StatusProposed}
	tests := []struct {
		action, rule, want string
		err                error
	}{
		{"accept", "", StatusAccepted, nil},
		{"reject", "", StatusRejected, nil},
		{"edit", "price >= 0", StatusAccepted, nil},
		{"edit", "price >= other.price", "", ErrBadRule},
		{"delete", "", "", ErrBadCheck},
	}
	for _, tt := range tests {
		got, err := ReviewCheck(c, tt.action, Edit{Rule: tt.rule}, retailColumns)
		if !errors.Is(err, tt.err) || (err == nil && got.Status != tt.want) {
			t.Fatalf("%s: %+v %v", tt.action, got, err)
		}
		if tt.action == "edit" && err == nil && got.Rule != "price >= 0" {
			t.Fatalf("rule = %q", got.Rule)
		}
	}
}

func TestReviewCheckChangesTheKind(t *testing.T) {
	c := Check{ID: "p", Kind: KindRule, Column: "quantity", Rule: "quantity >= 0", Explain: "old", Status: StatusProposed}
	tests := []struct {
		kind, want string
		err        error
	}{
		{"", KindRule, nil},
		{KindExpected, KindExpected, nil},
		{KindRule, KindRule, nil},
		{"learned", "", ErrBadCheck},
	}
	for _, tt := range tests {
		got, err := ReviewCheck(c, "edit", Edit{Rule: "quantity < 0 AND invoice LIKE 'C%'", Kind: tt.kind}, retailColumns)
		if !errors.Is(err, tt.err) || (err == nil && (got.Kind != tt.want || got.Explain != "old" || got.Status != StatusAccepted)) {
			t.Fatalf("%q: %+v %v", tt.kind, got, err)
		}
	}
}

func TestMergeProposedKeepsReviewedChecks(t *testing.T) {
	existing := []Check{{ID: "a", Status: StatusRejected}}
	fresh := []Check{{ID: "a", Status: StatusProposed}, {ID: "b", Status: StatusProposed}}
	if got := MergeProposed(existing, fresh); len(got) != 1 || got[0].ID != "b" {
		t.Fatalf("got %+v", got)
	}
}

func TestAcceptedExpectedCheckReplacesTheCancellationRule(t *testing.T) {
	checks := []Check{
		{ID: "p", Kind: KindExpected, Rule: "quantity < 0 AND invoice LIKE 'C%'", Explain: "Cancellations carry negative quantities.", Status: StatusAccepted},
		{ID: "q", Kind: KindExpected, Rule: "price < 0", Explain: "no", Status: StatusProposed},
		MarkExpected(Finding{CheckID: "pattern:stock_code", Column: "stock_code"}, "Fees and notes."),
	}
	c := Context{Expected: CollectExpected(checks)}
	if !HasExpectedColumns(c.Expected) {
		t.Fatal("no expected columns")
	}
	for _, f := range []Finding{{Kind: "non_negative", Column: "quantity"}, {Kind: "pattern", Column: "invoice"}, {CheckID: "pattern:stock_code", Kind: "pattern", Column: "stock_code"}} {
		if fit := FitFinding(f, c); fit.Kind != "expected" {
			t.Fatalf("%+v: %+v", f, fit)
		}
	}
	if fit := FitFinding(Finding{Kind: "non_negative", Column: "price"}, c); fit.Kind != "fix" {
		t.Fatalf("price fit = %+v", fit)
	}
	if fit := FitFinding(Finding{Kind: KindRule, Column: "price"}, Context{}); fit.Kind != "fix" {
		t.Fatalf("rule fit = %+v", fit)
	}
	needs := BuildNeeds([]Finding{{Kind: "non_negative", Column: "quantity", Failing: 22950}}, c)
	if len(needs) != 1 || !strings.Contains(needs[0], "22,950") || !strings.Contains(needs[0], "expected") {
		t.Fatalf("needs = %v", needs)
	}
}

func TestReadColumnsSkipsFunctionsKeywordsAndLiterals(t *testing.T) {
	got := ReadColumns(`regexp_like("stock_code", '^x') AND quantity < 0 OR quantity IS NULL`)
	if strings.Join(got, ",") != "stock_code,quantity" {
		t.Fatalf("got %v", got)
	}
}

func TestProposedRuleTouchingAnotherTableOrWritingIsNeverRunnable(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		column := rapid.SampledFrom(retailColumns).Draw(t, "column")
		bad := rapid.SampledFrom([]string{
			column + " IN (SELECT x FROM other)", "other.price > 0", column + " > 0; DELETE FROM t",
			column + " > 0 -- x", "INSERT INTO t VALUES (1)", column + " = sleep(1)", "exists(other)",
			"(" + column + " > 0", column + " /* x */ > 0", "UPDATE t SET " + column + " = 1",
		}).Draw(t, "bad")
		prefix := rapid.SampledFrom([]string{"", column + " > 0 AND ", "NOT "}).Draw(t, "prefix")
		rule := prefix + bad
		kept, _ := ValidateProposals([]Proposal{{Kind: KindRule, Column: column, Rule: rule, Explain: "x"}}, retailColumns)
		if len(kept) != 0 {
			t.Fatalf("stored %q", rule)
		}
		if IsRunnable(Check{Rule: rule, Status: StatusAccepted}, retailColumns) {
			t.Fatalf("runnable %q", rule)
		}
		if _, err := ReviewCheck(Check{}, "edit", Edit{Rule: rule}, retailColumns); err == nil {
			t.Fatalf("edit accepted %q", rule)
		}
	})
}
