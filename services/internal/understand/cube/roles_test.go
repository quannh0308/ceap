package cube

import "testing"

func TestABankWithNoOutcomeLeadsWithFinanceAndCardFraudWithTheRiskLead(t *testing.T) {
	bank := Plan{Shape: ShapeTransaction}
	card := Plan{Shape: ShapeTransaction, Outcome: "is_fraud"}
	if r, _ := PickRole(bank.Shape, "", RolesOf(bank, false)); r.ID != "finance" {
		t.Fatalf("bank lead %+v", r)
	}
	if r, _ := PickRole(card.Shape, "", RolesOf(card, false)); r.ID != "risk_lead" {
		t.Fatalf("card lead %+v", r)
	}
	if r, _ := PickRole(bank.Shape, "", RolesOf(bank, true)); r.ID != "shop_owner" {
		t.Fatalf("shop lead %+v", r)
	}
	if RolesOf(Plan{Shape: ShapeTrip}, false) != RolesShape || len(Roles(ShapeTransaction, RolesBank)) != 3 {
		t.Fatal("role sets")
	}
	risk, _ := PickRole(card.Shape, "", RolesShape)
	if _, why := risk.can(ShapeTransaction, ActForecast); why != "the finance team acts on this, not you, the risk lead, so it ranks lower" {
		t.Fatalf("why %q", why)
	}
}
