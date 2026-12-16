package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func TestADatasetShowsEachStepsEstimateAndActualAndAnyRefusal(t *testing.T) {
	d := dataset.Dataset{ID: "a", Version: 1, Status: dataset.StatusFailed,
		Costs:   []dataset.StepCost{{Step: "ingest", Estimate: 0.44, Actual: 0.03, HasActual: true}, {Step: "profile", Estimate: 0.44}},
		Refusal: &dataset.Refusal{Step: "checks", Unit: "u_fraud", UnitName: "Fraud", Limit: 0.3, Used: 0.1, Estimate: 0.44, Message: "checks did not start"}}
	got := convertDataset(d)
	costs := *got.Costs
	if len(costs) != 2 || *costs[0].ActualUsd != 0.03 || costs[1].ActualUsd != nil || costs[1].EstimateUsd != 0.44 {
		t.Fatalf("costs %+v", costs)
	}
	if r := got.Refusal; r == nil || r.UnitName != "Fraud" || r.LimitUsd != 0.3 || r.UsedUsd != 0.1 || r.EstimateUsd != 0.44 {
		t.Fatalf("refusal %+v", r)
	}
	if plain := convertDataset(dataset.Dataset{ID: "b"}); plain.Costs != nil || plain.Refusal != nil {
		t.Fatalf("no costs %+v", plain)
	}
}
