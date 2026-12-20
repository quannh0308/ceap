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
