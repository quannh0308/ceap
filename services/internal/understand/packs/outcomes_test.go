package packs

import (
	"regexp"
	"testing"
)

func bankPacks(t *testing.T) []Pack {
	t.Helper()
	active, err := Resolve(loadAll(t), []string{"general@1.0.0", "bank@1.0.0"})
	if err != nil {
		t.Fatal(err)
	}
	return active
}

func paysimFacts() []TableFacts {
	return []TableFacts{{Dataset: "paysim", Rows: 5000, Columns: []Column{
		{Name: "step", Role: "transaction_time", Distinct: 743}, {Name: "type", Role: "transaction_type", Distinct: 5},
		{Name: "amount", Role: "amount", Distinct: 4990}, {Name: "nameOrig", Role: "client", Distinct: 5000},
		{Name: "nameDest", Role: "account", Distinct: 4999}, {Name: "isFraud", Role: "fraud_flag", Distinct: 2},
		{Name: "isFlaggedFraud", Role: "fraud_flag", Distinct: 2},
	}}}
}

func bankFacts() []TableFacts {
	return []TableFacts{
		{Dataset: "bank_accounts", Rows: 3000, Columns: []Column{{Name: "account_id", Role: "account", Distinct: 3000}}},
		{Dataset: "bank_transactions", Rows: 60000, Columns: []Column{
			{Name: "txn_time", Role: "transaction_time", Distinct: 59000}, {Name: "amount", Role: "amount", Distinct: 50000},
			{Name: "account_id", Role: "account", Distinct: 3000}, {Name: "is_fraud", Role: "fraud_flag", Distinct: 2},
		}},
		{Dataset: "bank_cards", Rows: 1200, Columns: []Column{{Name: "card_id", Role: "card", Distinct: 1200}}},
	}
}

func byName(answers []Answer) map[string]Answer {
	out := map[string]Answer{}
	for i := range answers {
		out[answers[i].Name] = answers[i]
	}
	return out
}

func TestOutcomesOnPaySim(t *testing.T) {
	got := byName(Outcomes(bankPacks(t), paysimFacts()))
	if a := got["fraud"]; a.State != StateCanLearn || a.App != "fraud-check" || a.Flag != "isFraud" || a.Next != "Install the Fraud check app" {
		t.Errorf("fraud = %+v", a)
	}
	if a := got["dormant-account"]; a.State != StateRefused || a.Reason != "each account has 1 transaction (4,999 accounts in 5,000 rows), so no account has a later transaction to predict" {
		t.Errorf("dormant = %+v", a)
	}
	if a := got["cross-sell"]; a.State != StateMissing || a.Missing != "a card table" {
		t.Errorf("cross-sell = %+v", a)
	}
	if a := got["loan-default"]; a.State != StateMissing || a.Missing != "a loan table" {
		t.Errorf("loan default = %+v", a)
	}
}

func TestOutcomesOnTheBankFixture(t *testing.T) {
	got := byName(Outcomes(bankPacks(t), bankFacts()))
	if a := got["fraud"]; a.State != StateCanLearn || a.Dataset != "bank_transactions" {
		t.Errorf("fraud = %+v", a)
	}
	for _, name := range []string{"dormant-account", "cross-sell"} {
		if a := got[name]; a.State != StateMissing || a.Reason != "CEAP does not learn this on accounts yet" {
			t.Errorf("%s = %+v", name, a)
		}
	}
	loans := append(bankFacts(), TableFacts{Dataset: "bank_loans", Rows: 400, Columns: []Column{{Name: "loan_id", Role: "loan", Distinct: 400}}})
	if a := byName(Outcomes(bankPacks(t), loans))["loan-default"]; a.State != StateRefused || a.Reason == "" {
		t.Errorf("loan default = %+v", a)
	}
}

func TestOutcomesNameTheMissingColumnOnAMatchingTable(t *testing.T) {
	facts := []TableFacts{{Dataset: "tx", Rows: 10, Columns: []Column{{Name: "t", Role: "transaction_time"}, {Name: "a", Role: "amount"}}}}
	if a := byName(Outcomes(bankPacks(t), facts))["fraud"]; a.Missing != "a fraud flag column on the transaction table" {
		t.Errorf("fraud = %+v", a)
	}
	if got := Outcomes(nil, facts); len(got) != 0 {
		t.Errorf("no packs gave %+v", got)
	}
}

func TestDormantCountsNoMoreAccountsThanRows(t *testing.T) {
	facts := paysimFacts()
	facts[0].Columns[4].Distinct = 5028
	if a := byName(Outcomes(bankPacks(t), facts))["dormant-account"]; a.Reason != "each account has 1 transaction (5,000 accounts in 5,000 rows), so no account has a later transaction to predict" {
		t.Errorf("dormant = %+v", a)
	}
}

func TestOutcomesNeverNameAMilestone(t *testing.T) {
	spec := regexp.MustCompile(`(?i)milestone\s*\d`)
	for _, a := range append(Outcomes(bankPacks(t), bankFacts()), Outcomes(bankPacks(t), paysimFacts())...) {
		if spec.MatchString(a.Reason) || spec.MatchString(a.Next) {
			t.Errorf("%s names a milestone: %q / %q", a.Name, a.Reason, a.Next)
		}
	}
}
