package api

import (
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestSearchFindsABankFamilyByWhatItsTaggedColumnsHold(t *testing.T) {
	f := home.Family{ID: "fin_account", Name: "Fin", Tags: []business.RoleTag{
		{Dataset: "fin_trans", Column: "operation", Pack: "bank@1.1.0", PackRole: "transaction_type"},
		{Dataset: "fin_trans", Column: "type", Pack: "bank@1.1.0", PackRole: "transaction_type"},
		{Dataset: "fin_trans", Column: "x", Pack: "nope@1", PackRole: "transaction_type"},
		{Dataset: "fin_trans", Column: "y"},
	}}
	got := packRoleWords(&f)
	if !strings.Contains(got, "withdrawal") || strings.Count(got, "withdrawal") != 1 {
		t.Fatalf("words %q", got)
	}
}
