package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestADatasetModelGetsAPortfolioRowInWords(t *testing.T) {
	feeds := "Review the transactions the fraud model ranks highest"
	champion := gen.LearnedModel{Name: "label-paysim_full-is_fraud", State: "champion", Outcome: "Learn which transactions are fraud", Entity: "transaction",
		Card: &gen.OutcomeCard{State: "passed"}, Action: &gen.ModelAction{Feeds: &feeds}}
	r, ok := datasetModelRow("paysim_full", &champion)
	if !ok || r.Name != "Which transactions are fraud" || r.Decider != "model" || r.Verdict != "In use: it feeds review the transactions the fraud model ranks highest." || r.Ref != "label-paysim_full-is_fraud@paysim_full" {
		t.Fatalf("row %+v", r)
	}
	tip := gen.LearnedModel{Name: "taxi-tip", State: "champion", Outcome: "tip_amount >= 0.2 * fare_amount", Entity: "taxi ride"}
	if r, _ := datasetModelRow("nyc_yellow", &tip); r.Name != "Taxi tip" || r.Outcome != "an outcome of each taxi ride CEAP read from the data" {
		t.Fatalf("row %+v", r)
	}
	failed := gen.LearnedModel{Name: "label-card_history-is_fraud", State: "suggested", Outcome: "Learn which card payments are fraud", Card: &gen.OutcomeCard{State: "failed"}}
	if r, ok := datasetModelRow("card_history", &failed); !ok || r.Trust.Trusted || r.Health.State != "attention" {
		t.Fatalf("row %+v", r)
	}
	for _, m := range []gen.LearnedModel{{Name: "fraud", State: "by_app"}, {Name: "churn", State: "refused"}, {Name: "label-x", State: "suggested"}} {
		if _, ok := datasetModelRow("f", &m); ok {
			t.Fatalf("%s has a row", m.Name)
		}
	}
}
