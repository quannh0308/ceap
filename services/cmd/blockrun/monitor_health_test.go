package main

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/health"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

type driftLake struct {
	Lake
	features []health.Feature
	asked    string
}

func (l *driftLake) GetJSON(_ context.Context, key string, v any) error {
	l.asked = key
	v.(*struct {
		Features []health.Feature `json:"features"`
	}).Features = l.features
	return nil
}

func TestRecipeHealthCarriesTheEmbedJobsShares(t *testing.T) {
	lake := &driftLake{features: []health.Feature{{Feature: "photo", Kind: health.KindEmbeddingShare, PSI: 0.88, State: health.Drifted}, {Feature: "other", Kind: "categorical"}}}
	old := world.Lake
	world.Lake = lake
	defer func() { world.Lake = old }()
	data := map[string]any{"dataVersion": float64(7), "embeddingDrift": "embed/run-1/drift.json"}
	features, err := embeddingFeatures(context.Background(), data)
	if err != nil || lake.asked != "embed/run-1/drift.json" || len(features) != 1 {
		t.Fatalf("features %+v asked %q (%v)", features, lake.asked, err)
	}
	b := &runner.BlockInput{Flow: mr.FlowInput{RecipeID: "any-recipe", ModelVersion: 4, RunID: "run-1"}, Recipe: mr.Recipe{RecipeID: "any-recipe"}}
	found := map[string]any{"psiScore": 0.05, "flag": false}
	r := recipeHealth(b, data, found, "Score drift against the champion: PSI 0.050.", 1000, features, nil)
	if r.Ref != "recipe:any-recipe" || r.DataVersion != 7 || r.ModelVersion != 4 || r.RunID != "run-1" {
		t.Fatalf("record %+v", r)
	}
	if r.State != health.Watch || len(r.Flags) != 1 || r.Flags[0] != "drift:photo" || r.Drift.Features[0].Kind != health.KindEmbeddingShare {
		t.Fatalf("state %s %v", r.State, r.Flags)
	}
	if again := recipeHealth(b, data, found, "Score drift against the champion: PSI 0.050.", 1000, features, &r); again.State != health.Attention {
		t.Fatalf("a held flag reads %s", again.State)
	}
	none, err := embeddingFeatures(context.Background(), map[string]any{})
	if err != nil || len(none) != 0 {
		t.Fatal(none, err)
	}
	tabular := recipeHealth(b, map[string]any{"dataVersion": float64(7)}, map[string]any{"psiScore": 0.3, "flag": true}, "Score drift against the champion: PSI 0.300.", 200, none, nil)
	if len(tabular.Drift.Features) != 0 || tabular.State != health.NotMonitored || tabular.Drift.Prediction.State != health.Drifted {
		t.Fatalf("tabular %+v", tabular)
	}
	unread := recipeHealth(b, map[string]any{"dataVersion": float64(7)}, map[string]any{"flag": false}, "The champion stores no score reference yet, so drift is not read.", 1000, none, nil)
	if unread.State != health.NotMonitored || unread.Reason != "nothing was read on this data version: the champion stores no score reference yet, so drift is not read" {
		t.Fatalf("a monitor that read nothing reads %s: %s", unread.State, unread.Reason)
	}
}
