package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/prove/audit"
)

func TestDescribeEntryRewordsOlderEntries(t *testing.T) {
	cases := map[string]string{
		"edit the proposal we-want-more-repeat-customers (from before the audit trail)": `Edited the proposal "We want more repeat customers" (from before the audit trail)`,
		"accept the proposal goal-more-reviews-on-products-with-none":                   `Accepted the proposal "More reviews on products with none"`,
		"uninstall app:csv-url-connector (from before the audit trail)":                 "Uninstalled the app csv-url-connector (from before the audit trail)",
	}
	for in, want := range cases {
		if got := describeEntry(&audit.Entry{Text: in, Legacy: true}); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
	if got := describeEntry(&audit.Entry{Text: "edit the proposal x"}); got != "edit the proposal x" {
		t.Errorf("a new entry keeps its text: %q", got)
	}
}

func TestDecidedMemoFindsTheMemoOfAProposalDecision(t *testing.T) {
	accept := audit.Entry{Verb: "accept", Object: audit.Object{Kind: "proposal", ID: "olist_orders_full/cut-bad-reviews"}}
	if got := decidedMemo(&accept); got != "olist-orders-full-cut-bad-reviews" {
		t.Fatalf("proposal: %q", got)
	}
	approve := audit.Entry{Verb: "approve_memo", Object: audit.Object{Kind: "memo", ID: "m1"}}
	share := audit.Entry{Verb: "share", Object: audit.Object{Kind: "memo", ID: "m1"}}
	if decidedMemo(&approve) != "m1" || decidedMemo(&share) != "" {
		t.Fatal("only a decision counts")
	}
}
