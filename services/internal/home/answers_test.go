package home

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/business"
	"github.com/quannh0308/ceap/services/internal/packs"
)

func TestPagesFollowTheColumnRoles(t *testing.T) {
	if got := FindPages(BuildFamily(olistGroup(), nil)); !got.Products || !got.Customers {
		t.Fatalf("olist pages %+v", got)
	}
	f := BuildFamily(paysimGroup(), []business.RoleTag{{Dataset: "paysim", Column: "type", Role: "category"}})
	if got := FindPages(f); got.Products || got.Customers {
		t.Fatalf("paysim pages %+v", got)
	}
}

func TestAShopFamilyHasNoAnswersAndNoFraudAction(t *testing.T) {
	x := olistFacts()
	if got := Answers(x.Family); len(got) != 0 {
		t.Fatalf("answers %+v", got)
	}
	x.Answers = []packs.Answer{{Name: "fraud", State: packs.StateCanLearn, Dataset: "olist_orders", Flag: "is_fraud"}}
	x.Installed = []string{FraudApp}
	if _, ok := fraudAction(x); ok {
		t.Fatal("an installed Fraud check app is suggested again")
	}
}

func TestALinesTableKeyedByItemIsCountedAsOrderLines(t *testing.T) {
	tb := retailGroup().Tables[0]
	tb.Key = []string{"stock_code"}
	if got := classifyByColumns(tb); got != RoleLines {
		t.Fatalf("role %s", got)
	}
}
