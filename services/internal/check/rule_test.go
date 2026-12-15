package check

import (
	"errors"
	"strings"
	"testing"

	"pgregory.net/rapid"
)

var retail = []string{"invoice", "stock_code", "quantity", "price", "Customer ID"}

func TestValidateRule(t *testing.T) {
	tests := []struct {
		name string
		rule string
		ok   bool
	}{
		{"cancellation", "quantity < 0 AND invoice LIKE 'C%'", true},
		{"pattern", "regexp_like(stock_code, '^[0-9]{5}[A-Z]?$')", true},
		{"quoted column", `"Customer ID" IS NULL`, true},
		{"escaped quote", "invoice = 'it''s'", true},
		{"cast", "CAST(price AS double) >= 0.5", true},
		{"in list", "quantity IN (4, 5) AND NOT (price < 1)", true},
		{"subquery", "quantity IN (SELECT quantity FROM other)", false},
		{"other table", "orders.total > 0", false},
		{"write", "quantity > 0; DROP TABLE x", false},
		{"comment", "quantity > 0 -- x", false},
		{"function not allowed", "pg_sleep(10) = 1", false},
		{"unknown column", "discount > 0", false},
		{"not a condition", "quantity + 1", false},
		{"unbalanced", "(quantity > 0", false},
		{"closes first", ")quantity > 0(", false},
		{"empty", "", false},
		{"too long", "quantity > " + strings.Repeat("1", MaxRuleLength), false},
		{"unknown quoted", `"ghost" IS NULL`, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateRule(tt.rule, retail)
			if (err == nil) != tt.ok || (err != nil && !errors.Is(err, ErrBadRule)) {
				t.Fatalf("ValidateRule(%q) = %v, want ok=%v", tt.rule, err, tt.ok)
			}
		})
	}
}

func TestRuleThatReadsOrWritesAnotherTableIsNeverAllowed(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		word := rapid.SampledFrom([]string{"select", "from", "insert", "update", "delete", "drop", "join", "other_table"}).Draw(t, "word")
		prefix := rapid.SampledFrom([]string{"quantity > 0 AND ", "", "invoice LIKE 'C%' OR "}).Draw(t, "prefix")
		rule := prefix + rapid.SampledFrom([]string{word + " = 1", "quantity IN (" + word + " x)", word}).Draw(t, "shape")
		if err := ValidateRule(rule, retail); err == nil {
			t.Fatalf("rule %q was allowed", rule)
		}
	})
}
