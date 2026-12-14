package check

import (
	"testing"

	"pgregory.net/rapid"
)

func TestExplainFinding(t *testing.T) {
	same, up, down := int64(5), int64(1), int64(9)
	tests := []struct {
		f    Finding
		want string
	}{
		{Finding{Kind: "not_empty", Column: "customer_id", Failing: 243007}, "243,007 rows have no customer id."},
		{Finding{Kind: "unique_key", Column: "order_id", Failing: 2}, "2 rows share their order id with another row, though it is meant to be unique."},
		{Finding{Kind: "non_negative", Column: "quantity", Failing: 22950}, "22,950 rows have a negative quantity."},
		{Finding{Kind: "pattern", Column: "stock_code", Failing: 6093}, "In 6,093 rows, the stock code is shaped unlike the other values."},
		{Finding{Kind: "fresh", Column: "invoice_date", Failing: 1}, "The newest invoice date did not move forward since the previous version."},
		{Finding{Kind: "volume", Column: "invoice_date", Failing: 1200}, "1,200 rows fall on days with an unusual number of rows."},
		{Finding{Kind: "relation", Column: "order_id", Failing: 4, Joined: "reviews"}, "4 rows have no matching row in reviews (matched on order id)."},
		{Finding{Kind: "anomaly", Failing: 1068}, "1,068 rows look unlike the rest of the data: their values together sit far from the usual ones."},
		{Finding{Kind: "anomaly", Note: "Skipped: too big."}, "Skipped: too big."},
		{Finding{Kind: "rule", Column: "price", Failing: 3}, "3 rows break the check on price."},
		{Finding{Kind: "not_empty", Column: "x", Failing: 5, Previous: &same}, "5 rows have no x. The same as in the previous version."},
		{Finding{Kind: "not_empty", Column: "x", Failing: 5, Previous: &up}, "5 rows have no x. That is up from 1 in the previous version."},
		{Finding{Kind: "not_empty", Column: "x", Failing: 5, Previous: &down}, "5 rows have no x. That is down from 9 in the previous version."},
	}
	for _, tt := range tests {
		if got := ExplainFinding(tt.f); got != tt.want {
			t.Errorf("got %q, want %q", got, tt.want)
		}
	}
}

func TestSelectFailingKeepsOnlyFailingChecksMostRowsFirst(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		counts := rapid.SliceOf(rapid.Int64Range(0, 1000)).Draw(t, "counts")
		all := make([]Finding, len(counts))
		failing := 0
		for i, c := range counts {
			all[i] = Finding{CheckID: string(rune('a' + i%26)), Failing: c}
			if c > 0 {
				failing++
			}
		}
		got := SelectFailing(all)
		if len(got) != failing {
			t.Fatalf("got %d, want %d", len(got), failing)
		}
		for i := 1; i < len(got); i++ {
			if got[i].Failing > got[i-1].Failing {
				t.Fatalf("not sorted: %v", got)
			}
		}
	})
}

func TestSelectFailingKeepsANotedFinding(t *testing.T) {
	got := SelectFailing([]Finding{{CheckID: "a"}, {CheckID: "anomaly:rows", Note: "Skipped."}})
	if len(got) != 1 || got[0].CheckID != "anomaly:rows" {
		t.Fatalf("got %v", got)
	}
}
