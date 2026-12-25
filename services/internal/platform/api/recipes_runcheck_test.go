package api

import (
	"context"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func columnRecipe(id, table string, data map[string]any) map[string]any {
	return map[string]any{
		"schema": 1, "recipeId": id, "title": "Orders that are delivered", "family": "shop_orders", "table": table, "purpose": "classify",
		"unit": map[string]any{"kind": "customer", "key": []any{"customer_id"}},
		"blocks": map[string]any{
			"data":     map[string]any{"source": "default", "version": 1, "settings": data},
			"features": map[string]any{"source": "prompt", "version": 1, "settings": map[string]any{}},
			"target": map[string]any{"source": "prompt", "version": 1, "settings": map[string]any{"label": "column", "table": table, "version": 1,
				"condition": "customer_id is not null"}},
			"train":  map[string]any{"source": "default", "version": 1, "settings": map[string]any{"model": id}},
			"select": map[string]any{"source": "default", "version": 1, "settings": map[string]any{"rule": "top_n", "n": 50}},
		},
		"arms": map[string]any{"kind": "salted", "holdout": 0.2}, "approve": "every_run", "rateLimit": map[string]any{"perSecond": 5, "burst": 10},
	}
}

func (g recipeRig) save(t *testing.T, raw map[string]any) gen.RecipeSaved {
	t.Helper()
	body := gen.ModelRecipeJson(raw)
	out, err := g.s.CreateRecipe(context.Background(), gen.CreateRecipeRequestObject{Id: "shop_orders", Body: &gen.RecipeCreate{Recipe: &body}})
	if err != nil {
		t.Fatal(err)
	}
	return gen.RecipeSaved(out.(gen.CreateRecipe200JSONResponse))
}

func reasons(s gen.RecipeSaved) string {
	var out []string
	for _, p := range s.Problems {
		out = append(out, p.Field+": "+p.Reason)
	}
	return strings.Join(out, "; ")
}

func TestASaveRefusesWhatTheRunWouldRefuseAndStoresTheBlocksItsRunsCheck(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	noTime := g.save(t, columnRecipe("customers-no-time", "shop_customers", map[string]any{"key": []any{"customer_id"}}))
	if noTime.Saved || !strings.Contains(reasons(noTime), "no time column") {
		t.Fatalf("a column label on a table with no time column saved: %+v", noTime)
	}
	wrongTime := g.save(t, columnRecipe("customers-wrong-time", "shop_customers", map[string]any{"key": []any{"customer_id"}, "time": "order_purchase_timestamp"}))
	if wrongTime.Saved || !strings.Contains(reasons(wrongTime), "column order_purchase_timestamp is not in shop_customers") {
		t.Fatalf("a time column of another table saved: %+v", wrongTime)
	}
	stale := columnRecipe("orders-stale", "shop_orders", map[string]any{"key": []any{"customer_id"}, "time": "order_purchase_timestamp"})
	stale["blocks"].(map[string]any)["target"].(map[string]any)["settings"].(map[string]any)["version"] = 2
	if got := g.save(t, stale); got.Saved || !strings.Contains(reasons(got), "the target block reads shop_orders version 2, and the current data version of shop_orders is 1; set version 1") {
		t.Fatalf("a target on a data version that is not current saved: %+v", got)
	}
	good := g.save(t, columnRecipe("orders-delivered", "shop_orders", map[string]any{"key": []any{"customer_id"}, "time": "order_purchase_timestamp"}))
	if !good.Saved {
		t.Fatalf("%s", reasons(good))
	}
	for _, block := range []string{mr.BlockFeatures, mr.BlockTarget} {
		if b, err := g.store.GetBlock(ctx, "orders-delivered", block, 1); err != nil || b.Contract == "" {
			t.Fatalf("the %s block a run checks was not stored: %+v %v", block, b, err)
		}
	}
	if _, err := g.store.GetBlock(ctx, "orders-delivered", mr.BlockData, 1); err == nil {
		t.Fatal("a default block was stored as a block version")
	}
	v, _ := g.store.GetVersion(ctx, "orders-delivered", 1)
	rec, _ := v.Recipe()
	stored, _ := g.store.StoredContracts(ctx, "orders-delivered")
	if p := append(mr.RunProblems(rec, stored), mr.PinProblems(rec, g.s.currentVersions(ctx))...); len(p) != 0 {
		t.Fatalf("a saved recipe fails the run's own checks: %v", p)
	}
}

func TestTheRecipeCheckNamesAStoredRecipeItsRunWouldRefuse(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	raw, _ := mr.Parse(mustJSON(columnRecipe("orders-unstored", "shop_orders", map[string]any{"key": []any{"customer_id"}, "time": "order_purchase_timestamp"})))
	if err := g.store.PutVersion(ctx, raw, mr.Version{Version: 1, MadeBy: "old", MadeHow: "prompt"}); err != nil {
		t.Fatal(err)
	}
	got, err := g.s.GetRecipe(ctx, gen.GetRecipeRequestObject{Id: "shop_orders", Rid: "orders-unstored"})
	detail, _ := got.(gen.GetRecipe200JSONResponse)
	if err != nil || detail.Checks == nil || !strings.Contains(strings.Join(*detail.Checks, " "), "Its next run would be refused: version 1 of the features block was never saved") {
		t.Fatalf("%+v %v", detail.Checks, err)
	}
	if strings.Contains(strings.Join(*detail.Checks, " "), "blocks.") {
		t.Fatalf("a check line reads a field path: %v", *detail.Checks)
	}
}

func TestASaveWritesAnEventLabelsPlanAtItsTablesCurrentVersions(t *testing.T) {
	g := newRecipeRig()
	raw := repeatRecipe()
	raw["blocks"].(map[string]any)["data"] = map[string]any{"source": "default", "version": 1, "settings": map[string]any{
		"plan": map[string]any{"dataset": "shop_orders", "orders": map[string]any{"dataset": "shop_orders", "version": 7, "key": "order_id"}}}}
	if saved := g.save(t, raw); !saved.Saved {
		t.Fatalf("%s", reasons(saved))
	}
	v, _ := g.store.GetVersion(context.Background(), "shop-repeat", 1)
	rec, _ := v.Recipe()
	for _, p := range mr.Pins(rec) {
		if p.Version != 1 {
			t.Fatalf("a saved plan kept %s version %d; the current one is 1", p.Table, p.Version)
		}
	}
	if len(mr.Pins(rec)) == 0 {
		t.Fatal("the saved event label keeps no plan")
	}
}

// TestOneSaveAnswerListsEveryKindOfProblem fails when any check kind waits for another to pass: a rule problem, a
// range problem, a column problem, a stale data version and a required nested setting come back in one answer.
func TestOneSaveAnswerListsEveryKindOfProblem(t *testing.T) {
	g := newRecipeRig()
	raw := columnRecipe("orders-many", "shop_orders", map[string]any{"key": []any{"customer_id"}, "time": "order_purchase_timestamp"})
	blocks := raw["blocks"].(map[string]any)
	blocks["select"] = map[string]any{"source": "default", "version": 1, "settings": map[string]any{"rule": "no_such_rule", "n": -5}}
	blocks["features"] = map[string]any{"source": "default", "version": 1, "settings": map[string]any{"numbers": []any{"no_such_column"}, "inputs": []any{map[string]any{"inputKind": "text"}}}}
	target := blocks["target"].(map[string]any)["settings"].(map[string]any)
	target["version"], target["horizonDays"] = 2, -7
	got := reasons(g.save(t, raw))
	for _, want := range []string{"blocks.select.settings.rule: must be one of", "blocks.select.settings.n: must be at least 1; it is -5",
		"blocks.target.settings.horizonDays: must be at least 1; it is -7", "column no_such_column is not in shop_orders",
		"the target block reads shop_orders version 2, and the current data version of shop_orders is 1",
		"blocks.features.settings.inputs[0].column"} {
		if !strings.Contains(got, want) {
			t.Errorf("one answer is missing %q: %s", want, got)
		}
	}
}
