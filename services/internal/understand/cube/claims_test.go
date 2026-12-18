package cube

import (
	"context"
	"testing"
)

func paysimAmounts() map[string]float64 {
	return map[string]float64{"zero": 0, "amount_0": 40.6, "amount_1": 34.5, "amount_2": 14.9, "amount_3": 8.4,
		"rows_0": 532909, "rows_1": 2237500, "rows_2": 2151495, "rows_3": 1399284}
}

func TestAClaimThatCashOutHoldsTheLargestShareIsRefused(t *testing.T) {
	n := paysimAmounts()
	for _, text := range []string{
		"CASH_OUT holds the largest share of the amount at 34.5%.",
		"CASH_OUT, at 34.5%, moves the most money.",
		"CASH_OUT (34.5%) moves more than TRANSFER (40.6%).",
		"TRANSFER at 40.6% is lower than CASH_OUT at 34.5%.",
		"DEBIT holds the smallest share at 14.9%.",
	} {
		if CheckClaims(text, n) == nil {
			t.Fatalf("kept %q", text)
		}
	}
	for _, text := range []string{
		"TRANSFER holds the largest share of the amount at 40.6%; CASH_OUT follows at 34.5%.",
		"TRANSFER (40.6%) moves more than CASH_OUT (34.5%).",
		"PAYMENT holds the smallest share at 8.4%.",
		"Only types with at least 1,000 rows count; TRANSFER leads at 40.6%.",
		"No change in rides larger than 10.2% found.",
	} {
		if err := CheckClaims(text, n); err != nil {
			t.Fatalf("refused %q: %v", text, err)
		}
	}
}

func TestAPaySimPhrasingThatMisplacesTheLargestShareKeepsTheTemplateWords(t *testing.T) {
	a := Answer{Strength: StrengthObserved, Numbers: paysimAmounts(),
		Text: "Share of amount by type: TRANSFER 40.6% (532,909 rows); CASH_OUT 34.5% (2,237,500 rows); DEBIT 14.9% (2,151,495 rows); PAYMENT 8.4% (1,399,284 rows)."}
	q := Questions{Role: "risk_lead", Goals: []string{"know where the money moves"}, Asked: []Asked{{
		Question: Question{ID: "amount_type", Text: "Which type moves the most amount?", Method: MethodAggregate}, Answer: a}}}
	reply := `{"question": "Which type moves the most money?", "answer": "CASH_OUT holds the largest share of the amount at 34.5%, and TRANSFER holds 40.6%."}`
	Phrase(context.Background(), fakeConverse{reply: reply}, "m", &q)
	if q.Asked[0].Answer.Phrased || q.Asked[0].Answer.Text != a.Text {
		t.Fatalf("phrased %q", q.Asked[0].Answer.Text)
	}
}
