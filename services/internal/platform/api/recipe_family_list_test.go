package api

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestALiveRecipeModelIsListedOnAFamilyOutsideTheLearnedIndex(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.s.deps.Catalog = &fakeCatalog{datasets: []dataset.Dataset{{ID: "shop_orders", Version: 1, Status: dataset.StatusReady}}}
	g.create(t)
	if err := g.store.PutModel(ctx, "shop-repeat", mr.Model{Version: 1, RecipeVersion: 1, Ref: "shop-repeat", Path: "models/shop-repeat/1/", Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: "shop-repeat", Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	out, err := g.s.ListModels(ctx, gen.ListModelsRequestObject{})
	if err != nil {
		t.Fatal(err)
	}
	items := out.(gen.ListModels200JSONResponse).Items
	if !slices.ContainsFunc(items, func(r gen.ModelRow) bool {
		return r.Ref == "recipe:shop-repeat" && derefText(r.Family) == "shop_orders"
	}) {
		refs := []string{}
		for _, r := range items {
			refs = append(refs, r.Ref)
		}
		t.Fatalf("the live model of a family with no learned outcome is missing: %v", refs)
	}
}

func TestAFailedScoreRunSaysWhyTheModelIsNotChecked(t *testing.T) {
	why := "Batch scoring of a SageMaker xgboost version is not built yet."
	failed := []gen.RecipeRun{{Flow: mr.FlowScore, State: mr.RunFailed, Error: &why}, {Flow: mr.FlowTrain, State: mr.RunPassed}}
	h := scoreHealth(failed)
	if h.State != "not_monitored" || h.Reason != "Not checked on new data: the last score run failed, batch scoring of a SageMaker xgboost version is not built yet." {
		t.Fatalf("%+v", h)
	}
	if h := scoreHealth([]gen.RecipeRun{{Flow: mr.FlowTrain, State: mr.RunPassed}}); h.Reason != "No score run has checked this model on new data yet." {
		t.Fatalf("%+v", h)
	}
	if h := scoreHealth([]gen.RecipeRun{{Flow: mr.FlowScore, State: mr.RunFailed}}); !strings.Contains(h.Reason, "it recorded no reason") {
		t.Fatalf("%+v", h)
	}
}
