package check

import (
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"
)

func retailStoryFindings() []Finding {
	return []Finding{
		{Kind: "not_empty", Column: "customer_id", Failing: 243007, Share: 0.227669},
		{Kind: "volume", Column: "invoice_date", Failing: 48853, Share: 0.0457},
		{Kind: "non_negative", Column: "quantity", Failing: 22950, Share: 0.0215},
		{Kind: "pattern", Column: "invoice", Failing: 19500, Share: 0.018, Examples: []map[string]string{{"invoice": "C489449"}, {"invoice": "C489459"}}},
		{Kind: "pattern", Column: "stock_code", Failing: 7465, Share: 0.007, Examples: []map[string]string{{"stock_code": "POST"}}},
		{Kind: "not_empty", Column: "description", Failing: 4382, Share: 0.0041},
		{Kind: "non_negative", Column: "price", Failing: 5},
	}
}

func retailContext() Context {
	return Context{RowNoun: "product line", PIIColumns: []string{"customer_id"}, Templates: []string{"catalog-fill"}, Cancellation: "invoice"}
}

func TestBuildNeedsPutsTheFixableGapsFirstWithExactCounts(t *testing.T) {
	got := BuildNeeds(retailStoryFindings(), retailContext())
	want := []string{
		"4,382 product lines have no description.",
		"About 1 in 4 product lines (243,007) has no customer, so CEAP can't ask anyone about those.",
		"19,500 product lines are cancellations (the invoice starts with C) and show negative quantities, which is expected.",
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestFindCancellations(t *testing.T) {
	if got := FindCancellations(retailStoryFindings()); got != "invoice" {
		t.Fatalf("got %q", got)
	}
	mixed := []Finding{{Kind: "pattern", Column: "invoice", Examples: []map[string]string{{"invoice": "C1"}, {"invoice": "A1"}}}}
	if got := FindCancellations(mixed); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestFitFinding(t *testing.T) {
	c := retailContext()
	tests := []struct {
		f        Finding
		kind     string
		template string
	}{
		{Finding{Kind: "not_empty", Column: "description"}, "auto_fill", "catalog-fill"},
		{Finding{Kind: "pattern", Column: "invoice_no", Examples: []map[string]string{{"invoice_no": "X1"}}}, "explain", ""},
		{Finding{Kind: "not_empty", Column: "customer_id"}, "explain", ""},
		{Finding{Kind: "not_empty", Column: "country"}, "ask", ""},
		{Finding{Kind: "non_negative", Column: "quantity"}, "expected", ""},
		{Finding{Kind: "non_negative", Column: "price"}, "fix", ""},
		{Finding{Kind: "pattern", Column: "invoice"}, "expected", ""},
		{Finding{Kind: "pattern", Column: "stock_code", Examples: []map[string]string{{"stock_code": "POST"}}}, "explain", ""},
		{Finding{Kind: "unique_key", Column: "id"}, "fix", ""},
		{Finding{Kind: "fresh", Column: "day"}, "fix", ""},
		{Finding{Kind: "volume", Column: "day"}, "explain", ""},
		{Finding{Kind: "anomaly", Column: "row"}, "hold", ""},
	}
	for _, tt := range tests {
		fit := FitFinding(tt.f, c)
		if fit.Kind != tt.kind || fit.Template != tt.template || fit.Reason == "" || fit.Label == "" {
			t.Errorf("%s %s: %+v", tt.f.Kind, tt.f.Column, fit)
		}
	}
	if fit := FitFinding(Finding{Kind: "not_empty", Column: "description"}, Context{}); fit.Kind != "auto_fill" || fit.Template != "" || fit.Goal == "" {
		t.Fatalf("without the template %+v", fit)
	}
	if fit := FitFinding(Finding{Kind: "non_negative", Column: "quantity"}, Context{}); fit.Kind != "fix" {
		t.Fatalf("without cancellations %+v", fit)
	}
}

func TestFitFindingReadsTheMeasuredFillShare(t *testing.T) {
	share := func(v float64) *float64 { return &v }
	c := retailContext()
	c.KeyColumns = []string{"stock_code"}
	tests := []struct {
		name     string
		f        Finding
		c        Context
		kind     string
		template string
		reason   string
	}{
		{"high share with the template", Finding{Kind: "not_empty", Column: "description", Fillable: share(0.92)}, c, "auto_fill", "catalog-fill", "about 92% of these"},
		{"high share without a template", Finding{Kind: "not_empty", Column: "color", Fillable: share(0.8)}, c, "auto_fill", "", "same stock code"},
		{"low share with a contact", Finding{Kind: "not_empty", Column: "description", Fillable: share(0.4)}, c, "ask", "", "about 40%"},
		{"low share and no one to ask", Finding{Kind: "not_empty", Column: "description", Fillable: share(0.1)}, Context{}, "explain", "", "no one to ask"},
		{"no key", Finding{Kind: "not_empty", Column: "color", Fillable: share(0.95)}, Context{}, "auto_fill", "", "same item"},
	}
	for _, tt := range tests {
		fit := FitFinding(tt.f, tt.c)
		if fit.Kind != tt.kind || fit.Template != tt.template || !strings.Contains(fit.Reason, tt.reason) {
			t.Errorf("%s: %+v", tt.name, fit)
		}
	}
}

func TestDescribeFillableRoundsToAPercent(t *testing.T) {
	for share, want := range map[float64]string{0: "0%", 0.915: "92%", 1: "100%", 0.004: "0%"} {
		if got := DescribeFillable(share); got != want {
			t.Errorf("%v: %q", share, got)
		}
	}
}

func TestDescribeFinding(t *testing.T) {
	c := Context{}
	tests := map[string]Finding{
		"3 rows have no name.":                                                    {Kind: "not_empty", Column: "name", Failing: 3},
		"3 rows have a negative price.":                                           {Kind: "non_negative", Column: "price", Failing: 3},
		"3 rows have a code shaped unlike the others, such as these.":             {Kind: "pattern", Column: "code", Failing: 3},
		"3 rows have an invoice shaped unlike the others, such as these.":         {Kind: "pattern", Column: "invoice", Failing: 3},
		"3 rows have no customer.":                                                {Kind: "not_empty", Column: "customer_id", Failing: 3},
		"3 rows share their id with another row.":                                 {Kind: "unique_key", Column: "id", Failing: 3},
		"3 rows fall on days with an unusual number of rows.":                     {Kind: "volume", Column: "day", Failing: 3},
		"The newest day did not move forward since the previous version.":         {Kind: "fresh", Column: "day", Failing: 1},
		"12 rows have no matching row in m31_customers (matched on customer id).": {Kind: "relation", Column: "customer_id", Failing: 12, Joined: "m31_customers"},
	}
	for want, f := range tests {
		if got := DescribeFinding(f, c); got != want {
			t.Errorf("got %q want %q", got, want)
		}
	}
}

func TestOneIn(t *testing.T) {
	for share, want := range map[float64]string{0: "none of the", 0.9: "every", 0.2: "1 in 5", 0.227669: "1 in 4"} {
		if got := oneIn(share); got != want {
			t.Errorf("%v: got %q want %q", share, got, want)
		}
	}
}

func TestBuildNeedsNeverExceedsThreeAndKeepsCounts(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		n := rapid.IntRange(0, 12).Draw(t, "n")
		var list []Finding
		for i := range n {
			kind := rapid.SampledFrom([]string{"not_empty", "non_negative", "pattern", "volume", "unique_key"}).Draw(t, "kind")
			list = append(list, Finding{Kind: kind, Column: "c" + string(rune('a'+i)), Failing: int64(rapid.IntRange(1, 1000000).Draw(t, "failing"))})
		}
		needs := BuildNeeds(list, Context{})
		if len(needs) > MaxNeeds || (n > 0 && len(needs) == 0) {
			t.Fatalf("%d needs from %d findings", len(needs), n)
		}
	})
}

func TestPluralTurnsTheHeadNoun(t *testing.T) {
	tests := map[string]string{"product line on an invoice": "product lines on an invoice", "taxi trip": "taxi trips", "sales": "sales", "card payment of a day": "card payments of a day"}
	for in, want := range tests {
		if got := plural(Context{RowNoun: in}); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestAnExpectedRuleSplitsAFindingIntoExpectedAndTheRest(t *testing.T) {
	checks := []Check{{ID: "p", Kind: KindExpected, Rule: "quantity < 0 AND invoice LIKE 'C%'", Explain: "Cancellations carry negative quantities.", Status: StatusAccepted}}
	c := Context{Expected: CollectExpected(checks)}
	explained := Finding{CheckID: "non_negative:quantity", Kind: "non_negative", Column: "quantity", Source: SourceProposed, Failing: 19494}
	rest := Finding{CheckID: "non_negative:quantity" + RemainderSuffix, Kind: "non_negative", Column: "quantity", Source: "built_in", Failing: 3456}
	if fit := FitFinding(explained, c); fit.Kind != "expected" || fit.Reason != "Cancellations carry negative quantities." {
		t.Fatalf("explained %+v", fit)
	}
	if fit := FitFinding(rest, c); fit.Kind != "fix" {
		t.Fatalf("rest %+v", fit)
	}
	if got := DescribeFinding(rest, c); !strings.Contains(got, "3,456") || !strings.Contains(got, "no accepted expected rule explains them") {
		t.Fatalf("sentence %q", got)
	}
	marked := Context{Expected: CollectExpected(append(checks, MarkExpected(rest, "Stock adjustments.")))}
	if fit := FitFinding(rest, marked); fit.Kind != "expected" {
		t.Fatalf("marked rest %+v", fit)
	}
}

func TestAnEmptyColumnByDesignAsksForNothing(t *testing.T) {
	f := Finding{CheckID: "not_empty:airport_fee", Kind: "not_empty", Column: "airport_fee", Failing: 962_681_220, Share: 1}
	c := Context{RowNoun: "taxi ride", Empty: map[string]string{"airport_fee": "airport fee is not collected in this data."}}
	if fit := FitFinding(f, c); fit.Kind != "expected" || fit.Goal != "" {
		t.Fatalf("a column not collected gets no ask: %+v", fit)
	}
	if needs := BuildNeeds([]Finding{f}, c); len(needs) != 0 {
		t.Fatalf("a column not collected is no need: %v", needs)
	}
}
