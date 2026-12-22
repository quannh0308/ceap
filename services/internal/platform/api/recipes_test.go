package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type recordingFlows struct{ started []mr.FlowInput }

func (f *recordingFlows) StartFlow(_ context.Context, in mr.FlowInput) error {
	f.started = append(f.started, in)
	return nil
}

type objectOutputs struct{ s3 *recipetest.S3 }

func (o objectOutputs) ReadOutput(_ context.Context, key string) ([]byte, error) {
	v, ok := o.s3.Objects[key]
	if !ok {
		return nil, mr.ErrNotFound
	}
	return []byte(v), nil
}

type recipeRig struct {
	s     *Server
	store *mr.Store
	flows *recordingFlows
	s3    *recipetest.S3
}

func newRecipeRig() recipeRig {
	h := newHomeFixture()
	objects := &recipetest.S3{}
	store := mr.NewStore(recipetest.NewDB(), objects, "state", "artifacts")
	flows := &recordingFlows{}
	h.deps.Recipes = RecipeDeps{Store: store, Flows: flows, Outputs: objectOutputs{s3: objects}}
	h.deps.NewID = func() string { return "01TEST" }
	return recipeRig{s: NewServer(config.Config{}, h.deps), store: store, flows: flows, s3: objects}
}

func repeatRecipe() map[string]any {
	return map[string]any{
		"schema": 1, "recipeId": "shop-repeat", "title": "Buyers who order again", "family": "shop_orders", "table": "shop_orders", "purpose": "classify",
		"unit": map[string]any{"kind": "customer", "key": []any{"customer_id"}},
		"blocks": map[string]any{
			"target": map[string]any{"source": "default", "version": 1, "settings": map[string]any{"label": "repurchase", "horizonDays": 90}},
			"select": map[string]any{"source": "default", "version": 1, "settings": map[string]any{"rule": "top_n", "n": 50}},
			"send":   map[string]any{"source": "default", "version": 1, "settings": map[string]any{"kind": "list_only"}},
		},
		"arms": map[string]any{"kind": "salted", "holdout": 0.2}, "approve": "every_run", "rateLimit": map[string]any{"perSecond": 5, "burst": 10},
	}
}

func (g recipeRig) create(t *testing.T) {
	t.Helper()
	recipe := gen.ModelRecipeJson(repeatRecipe())
	out, err := g.s.CreateRecipe(context.Background(), gen.CreateRecipeRequestObject{Id: "shop_orders", Body: &gen.RecipeCreate{Recipe: &recipe}})
	saved, ok := out.(gen.CreateRecipe200JSONResponse)
	if err != nil || !ok || !saved.Saved {
		t.Fatalf("%+v %v", out, err)
	}
}

func TestARecipeIsCreatedCheckedListedAndRead(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	bad := repeatRecipe()
	bad["unit"] = map[string]any{"kind": "zone_hour", "key": []any{"place"}}
	recipe := gen.ModelRecipeJson(bad)
	out, err := g.s.CreateRecipe(ctx, gen.CreateRecipeRequestObject{Id: "shop_orders", Body: &gen.RecipeCreate{Recipe: &recipe}})
	saved, _ := out.(gen.CreateRecipe200JSONResponse)
	if err != nil || saved.Saved || len(saved.Problems) == 0 || !strings.Contains(saved.Problems[0].Reason+saved.Problems[len(saved.Problems)-1].Reason, "no zone-hour key") {
		t.Fatalf("%+v %v", saved, err)
	}
	g.create(t)
	list, err := g.s.ListRecipes(ctx, gen.ListRecipesRequestObject{Id: "shop_orders"})
	if rows := list.(gen.ListRecipes200JSONResponse).Recipes; err != nil || len(rows) != 1 || rows[0].RecipeId != "shop-repeat" {
		t.Fatalf("%+v %v", list, err)
	}
	got, err := g.s.GetRecipe(ctx, gen.GetRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat"})
	detail, _ := got.(gen.GetRecipe200JSONResponse)
	if err != nil || detail.Version != 1 || len(detail.Words) == 0 || detail.Live != nil {
		t.Fatalf("%+v %v", got, err)
	}
	if v := detail.Versions[0]; v.Recipe == nil || v.Words == nil || len(*v.Words) != len(detail.Words) {
		t.Fatalf("version 1 carries no body or words: %+v", v)
	}
	if _, err := g.s.GetRecipe(ctx, gen.GetRecipeRequestObject{Id: "other", Rid: "shop-repeat"}); !errors.Is(err, mr.ErrNotFound) {
		t.Fatalf("a recipe read through another family: %v", err)
	}
	wrong := repeatRecipe()
	wrong["family"] = "other"
	wr := gen.ModelRecipeJson(wrong)
	out, _ = g.s.CreateRecipe(ctx, gen.CreateRecipeRequestObject{Id: "shop_orders", Body: &gen.RecipeCreate{Recipe: &wr}})
	if out.(gen.CreateRecipe200JSONResponse).Saved {
		t.Fatal("a recipe of another family saved")
	}
}

func TestAcceptRunApproveAndRollBack(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	if _, err := g.s.StartRecipeRun(ctx, gen.StartRecipeRunRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeRunRequest{Flow: "score"}}); !errors.Is(err, mr.ErrNotLive) {
		t.Fatalf("a score run with no live version: %v", err)
	}
	v1 := 1
	if _, err := g.s.AcceptRecipe(ctx, gen.AcceptRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeAccept{RecipeVersion: &v1}}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.s.StartRecipeRun(ctx, gen.StartRecipeRunRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeRunRequest{Flow: "score"}}); err != nil {
		t.Fatal(err)
	}
	in := g.flows.started[0]
	if in.RecipeVersion != 1 || in.Flow != mr.FlowScore || in.RunID != "r-01TEST" {
		t.Fatalf("%+v", in)
	}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{RecipeVersion: 1}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.ParkRun(ctx, in, mr.BlockSend); err != nil {
		t.Fatal(err)
	}
	out, err := g.s.ApproveRecipeRun(ctx, gen.ApproveRecipeRunRequestObject{Id: "shop_orders", Rid: "shop-repeat", RunId: in.RunID})
	if err != nil || g.flows.started[1].Resume == nil || g.flows.started[1].Resume.Block != mr.BlockSend || out.(gen.ApproveRecipeRun200JSONResponse).Resumes == nil {
		t.Fatalf("%+v %v", out, err)
	}
	g.checkProposeAndRollback(t)
}

func (g recipeRig) checkProposeAndRollback(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	settings := map[string]any{"rule": "top_n", "n": 80}
	source := gen.RecipeBlockProposalSource("default")
	out, err := g.s.ProposeRecipeBlock(ctx, gen.ProposeRecipeBlockRequestObject{Id: "shop_orders", Rid: "shop-repeat", Block: "select", Body: &gen.RecipeBlockProposal{Source: &source, Settings: &settings}})
	saved, _ := out.(gen.ProposeRecipeBlock200JSONResponse)
	if err != nil || !saved.Saved || *saved.Version != 2 {
		t.Fatalf("%+v %v", out, err)
	}
	v2 := 2
	if _, err := g.s.AcceptRecipe(ctx, gen.AcceptRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeAccept{RecipeVersion: &v2}}); err != nil {
		t.Fatal(err)
	}
	v1 := 1
	back, err := g.s.RollbackRecipe(ctx, gen.RollbackRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeRollback{RecipeVersion: &v1}})
	if err != nil || back.(gen.RollbackRecipe200JSONResponse).Move.Kind != "rollback" {
		t.Fatalf("%+v %v", back, err)
	}
	got, _ := g.s.GetRecipe(ctx, gen.GetRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat"})
	detail := got.(gen.GetRecipe200JSONResponse)
	if detail.Version != 1 || len(detail.Moves) != 3 || len(detail.Versions) != 2 || len(detail.Runs) == 0 {
		t.Fatalf("%+v", detail)
	}
}

func TestBlockOutputsAndTheStubRoutes(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	in := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowTrain, RunID: "r-1", RecipeVersion: 1}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	g.s3.Objects = map[string]string{"executions/r-1/data/output.json": `{"block":"data"}`}
	if err := g.store.SetBlock(ctx, in, mr.BlockData, mr.BlockState{State: "passed", OutputKey: "executions/r-1/data/output.json"}); err != nil {
		t.Fatal(err)
	}
	out, err := g.s.GetRecipeBlockOutput(ctx, gen.GetRecipeBlockOutputRequestObject{Id: "shop_orders", Rid: "shop-repeat", RunId: "r-1", Block: "data"})
	if err != nil || out.(gen.GetRecipeBlockOutput200JSONResponse)["block"] != "data" {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := g.s.GetRecipeBlockOutput(ctx, gen.GetRecipeBlockOutputRequestObject{Rid: "shop-repeat", RunId: "r-1", Block: "train"}); !errors.Is(err, mr.ErrNotFound) {
		t.Fatalf("%v", err)
	}
	prompt := "pick buyers"
	for _, r := range []any{
		must(g.s.PostRecipeEvent(ctx, gen.PostRecipeEventRequestObject{})), must(g.s.GetRecipeLists(ctx, gen.GetRecipeListsRequestObject{})),
		must(g.s.UploadFamilyApp(ctx, gen.UploadFamilyAppRequestObject{Body: strings.NewReader("zip")})),
		must(g.s.CreateRecipe(ctx, gen.CreateRecipeRequestObject{Body: &gen.RecipeCreate{Prompt: &prompt}})),
		must(g.s.ProposeRecipeBlock(ctx, gen.ProposeRecipeBlockRequestObject{Body: &gen.RecipeBlockProposal{Prompt: &prompt}})),
	} {
		if !strings.Contains(strings.ToLower(typeName(r)), "501") {
			t.Errorf("%T is not a 501", r)
		}
	}
	off := NewServer(config.Config{}, Deps{})
	if _, err := off.ListRecipes(ctx, gen.ListRecipesRequestObject{}); !errors.Is(err, ErrRecipesOff) {
		t.Fatal(err)
	}
	for err, want := range map[error]int{ErrRecipesOff: 501, mr.ErrNotFound: 404, mr.ErrBadMove: 400, mr.ErrPointer: 409} {
		if status, _ := MapError(err); status != want {
			t.Errorf("%v: %d", err, status)
		}
	}
}

func must[T any](v T, _ error) any { return v }

func typeName(v any) string { return fmt.Sprintf("%T", v) }

func TestFactsNameTheUnitsAFamilyHas(t *testing.T) {
	g := newRecipeRig()
	f, _, err := g.s.loadFamily(context.Background(), "shop_orders")
	if err != nil {
		t.Fatal(err)
	}
	facts := factsOf(f)
	if facts.Units[mr.UnitCustomer][0] != "customer_id" || facts.Units[mr.UnitOrder][0] != "order_id" {
		t.Fatalf("%+v", facts.Units)
	}
	if _, ok := facts.Units[mr.UnitZoneHour]; ok {
		t.Fatal("a shop has no zone-hours")
	}
}

type failingPairs struct{ calls int }

func (p *failingPairs) MakePairs(context.Context, mr.Recipe, int) error {
	p.calls++
	return fmt.Errorf("%w: the zone neighbour table is not loaded", ErrNoPairs)
}

func TestAFailedPairStepLeavesTheLivePointerWhereItWas(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	raw, err := json.Marshal(map[string]any{
		"schema": 1, "recipeId": "busy-zones", "title": "Busy zone-hours", "family": "trips", "table": "trips", "purpose": "forecast",
		"unit":   map[string]any{"kind": "zone_hour", "key": []any{"zone"}},
		"blocks": map[string]any{"select": map[string]any{"source": "default", "version": 1, "settings": map[string]any{"rule": "peak"}}},
		"arms":   map[string]any{"kind": "pairs"}, "approve": "never",
	})
	if err != nil {
		t.Fatal(err)
	}
	r, err := mr.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := g.store.PutVersion(ctx, r, mr.Version{Version: 1, MadeBy: "t", MadeHow: "test"}); err != nil {
		t.Fatal(err)
	}
	pairs := &failingPairs{}
	g.s.deps.Recipes.Pairs = pairs
	v1 := 1
	_, err = g.s.AcceptRecipe(ctx, gen.AcceptRecipeRequestObject{Id: "trips", Rid: "busy-zones", Body: &gen.RecipeAccept{RecipeVersion: &v1}})
	if status, body := MapError(err); pairs.calls != 1 || status != 409 || !strings.Contains(body.Message, "zone neighbour table") {
		t.Fatalf("calls %d status %d %+v", pairs.calls, status, body)
	}
	if _, err := g.store.GetLive(ctx, "busy-zones"); !errors.Is(err, mr.ErrNotFound) {
		t.Fatalf("the pointer moved before the pair step passed: %v", err)
	}
}

func TestAcceptingAVersionWhoseTrainRunWaitsResumesThatRun(t *testing.T) {
	g := newRecipeRig()
	ctx := context.Background()
	g.create(t)
	in := mr.FlowInput{RecipeID: "shop-repeat", Flow: mr.FlowTrain, RecipeVersion: 1, RunID: "r-trained", Mode: mr.ModePractice, Origin: "2011-09-01"}
	if _, err := g.store.StartRun(ctx, in, mr.Pointer{}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.ParkRun(ctx, in, mr.BlockAccept); err != nil {
		t.Fatal(err)
	}
	v1 := 1
	out, err := g.s.AcceptRecipe(ctx, gen.AcceptRecipeRequestObject{Id: "shop_orders", Rid: "shop-repeat", Body: &gen.RecipeAccept{RecipeVersion: &v1}})
	if err != nil || out.(gen.AcceptRecipe200JSONResponse).Run == nil {
		t.Fatalf("%+v %v", out, err)
	}
	if len(g.flows.started) != 1 || g.flows.started[0].Resume == nil || g.flows.started[0].Resume.RunID != "r-trained" || g.flows.started[0].Resume.Block != mr.BlockAccept {
		t.Fatalf("accept started %+v", g.flows.started)
	}
	if _, err := g.store.GetLive(ctx, "shop-repeat"); !errors.Is(err, mr.ErrNotFound) {
		t.Fatalf("the API moved the pointer itself instead of the accept block: %v", err)
	}
}
