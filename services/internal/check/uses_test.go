package check

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

var retailColumnNames = []string{"invoice", "stock_code", "description", "quantity", "invoice_date", "price", "customer_id", "country"}

func TestChooseUses(t *testing.T) {
	low := 0.4
	tests := []struct {
		name     string
		findings []Finding
		pii      []string
		columns  []string
		want     []string
	}{
		{"retail", retailStoryFindings(), []string{"customer_id"}, retailColumnNames, []string{
			"Fill the 4,382 missing descriptions from other rows with the same stock code (catalog-fill).",
			"Send the 5 rows with a negative price to the owner of the data to fix (data-fix).",
		}},
		{"low fill share", []Finding{{Kind: "not_empty", Column: "description", Failing: 10, Fillable: &low}}, nil, retailColumnNames, []string{
			"Fill the 10 missing descriptions from other rows with the same stock code where they agree, and ask the catalog owner for the rest (catalog-fill).",
		}},
		{"orders", nil, []string{"customer_email"}, []string{"order_id", "customer_email", "review_score", "delivered_at"}, []string{
			"Ask customers for a review after their order is delivered (review-request).",
		}},
		{"payments", nil, nil, []string{"step", "amount", "name_orig"}, []string{
			"Hold risky payments and ask the account holder before they are released (fraud-check).",
		}},
		{"review column but no contact", nil, nil, []string{"order_id", "review_score"}, nil},
		{"description of a person is not filled", []Finding{{Kind: "not_empty", Column: "description", Failing: 3}}, []string{"description"}, retailColumnNames, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := Context{RowNoun: "product line", PIIColumns: tt.pii, KeyColumns: []string{"stock_code"}, Cancellation: "invoice"}
			var got []string
			for _, u := range ChooseUses(tt.findings, c, tt.columns) {
				got = append(got, u.Text)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatal(diff)
			}
		})
	}
}

func TestChooseUsesNeverListsMoreThanThreeAndNamesItsTemplate(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		cols := rapid.SliceOfDistinct(rapid.SampledFrom([]string{"amount", "account", "review", "customer_id", "description", "price"}), rapid.ID[string]).Draw(t, "cols")
		findings := []Finding{{Kind: "not_empty", Column: "description", Failing: 2}, {Kind: "unique_key", Column: "id", Failing: 1}}
		uses := ChooseUses(findings, Context{PIIColumns: []string{"customer_id"}}, cols)
		if len(uses) > MaxUses {
			t.Fatalf("%d uses", len(uses))
		}
		for _, u := range uses {
			if !strings.HasSuffix(u.Text, "("+u.Template+").") {
				t.Fatalf("use %q does not name %s", u.Text, u.Template)
			}
		}
	})
}

func TestMatchUsesKeepsTheWordingThatNamesEachTemplate(t *testing.T) {
	uses := []Use{{Template: "catalog-fill", Text: "Fill (catalog-fill)."}, {Template: "data-fix", Text: "Fix (data-fix)."}}
	points := []string{"fraud-check: hold payments", "Use catalog-fill to fill the 4 blanks from sibling rows."}
	want := []string{"Use catalog-fill to fill the 4 blanks from sibling rows.", "Fix (data-fix)."}
	if diff := cmp.Diff(want, MatchUses(points, uses)); diff != "" {
		t.Fatal(diff)
	}
	if got := MatchUses(points, nil); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
}

func TestBuildNeedsWritesAnExpectedRuleAsOneSentence(t *testing.T) {
	c := Context{RowNoun: "product line", Expected: map[string]string{"column:invoice": "Invoices that start with C are cancellations."}}
	got := BuildNeeds([]Finding{{Kind: "pattern", Column: "invoice", Failing: 19493}}, c)
	want := []string{"19,493 product lines look odd but are expected, because invoices that start with C are cancellations."}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if lowerFirst("CEAP marks them") != "CEAP marks them" || lowerFirst("A note") != "a note" {
		t.Fatal("lowerFirst changed an acronym or kept a capital")
	}
}
