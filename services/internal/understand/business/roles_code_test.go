package business

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func TestACodeColumnIsACategoryAndACountIsNoAmount(t *testing.T) {
	for name, want := range map[string]string{"payment_type": "category", "passenger_count": "other", "fare_amount": "amount"} {
		if got, _ := ruleRole(Table{}, dataset.ColumnProfile{Name: name, Type: "bigint", DistinctCount: 5}); got != want {
			t.Errorf("%s role = %s, want %s", name, got, want)
		}
	}
}

func TestStoredRolesOfACodeAndACountAreRevised(t *testing.T) {
	got := ReviseRoles([]RoleTag{{Column: "payment_type", Role: "score", Source: "rules"}, {Column: "passenger_count", Role: "amount", Source: "llm"},
		{Column: "fare_amount", Role: "amount", Source: "rules"}, {Column: "card_type", Role: "score", Source: "pack"}})
	if got[0].Role != "category" || got[1].Role != "other" || got[2].Role != "amount" || got[3].Role != "score" {
		t.Fatalf("roles = %+v", got)
	}
}

func TestAStoredLabelGetsTheBalanceAfterTheTransferAsLeakage(t *testing.T) {
	g := Group{Tables: []Table{{Dataset: "paysim", Columns: []dataset.ColumnProfile{{Name: "is_fraud"}, {Name: "amount"}, {Name: "newbalance_orig"}}}}}
	stored := []Label{{Dataset: "paysim", Column: "is_fraud"}}
	got := RefreshLeakage(g, stored)
	if len(got[0].Leakage) != 1 || got[0].Leakage[0].Column != "newbalance_orig" || len(stored[0].Leakage) != 0 {
		t.Fatalf("labels = %+v, stored = %+v", got, stored)
	}
}

func TestASurchargeTaggedAScoreReadsAsAnAmount(t *testing.T) {
	got := ReviseRoles([]RoleTag{{Column: "congestion_surcharge", Role: "score", Source: "llm"}, {Column: "review_score", Role: "score", Source: "llm"}})
	if got[0].Role != "amount" || got[1].Role != "score" {
		t.Fatalf("roles %+v", got)
	}
}
