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
