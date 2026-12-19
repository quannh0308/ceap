package api

import (
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestOnlyJudgedModelsCountAndPipelineSeesThemAsLearned(t *testing.T) {
	auc, at := 0.581, time.Date(2026, 12, 18, 5, 0, 0, 0, time.UTC)
	tip := gen.LearnedModel{Name: "taxi-tip", State: ModelChampion, Card: &gen.OutcomeCard{Auc: &auc, TrainedAt: &at}}
	fraud := gen.LearnedModel{Name: "fraud", State: ModelRejected}
	idea := gen.LearnedModel{Name: "churn", State: "suggested"}
	var models []brain.Model
	all := []gen.LearnedModel{tip, fraud, idea}
	for i := range all {
		if m, ok := judgedModel(&all[i]); ok {
			models = append(models, m)
		}
	}
	if len(models) != 2 || models[0].AUC == nil || *models[0].AUC != auc || models[0].TrainedAt != "2026-12-18T05:00:00Z" || models[1].State != ModelRejected {
		t.Fatalf("models %+v", models)
	}
	st, learned := mergeModels(brain.State{}, false, models)
	if !learned || len(st.Models) != 2 || st.LearnedAt != "2026-12-18T05:00:00Z" {
		t.Fatalf("merged %+v %v", st, learned)
	}
	if _, learned := mergeModels(brain.State{}, false, nil); learned {
		t.Fatal("no judged model is not learned")
	}
}
