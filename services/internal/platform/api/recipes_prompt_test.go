package api

import (
	"context"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type cannedModel struct {
	replies []string
	calls   int
}

func (m *cannedModel) Converse(context.Context, string, string) (text string, costUSD float64, err error) {
	m.calls++
	out := m.replies[0]
	if len(m.replies) > 1 {
		m.replies = m.replies[1:]
	}
	return out, 0.01, nil
}

func newPromptRig(m *cannedModel) recipeRig {
	h := newHomeFixture()
	objects := &recipetest.S3{}
	store := mr.NewStore(recipetest.NewDB(), objects, "state", "artifacts")
	flows := &recordingFlows{}
	h.deps.Recipes = RecipeDeps{Store: store, Flows: flows, Outputs: objectOutputs{s3: objects}}
	h.deps.FreeAsk.Model = m
	return recipeRig{s: NewServer(config.Config{}, h.deps), store: store, flows: flows, s3: objects}
}

func TestAPromptBecomesACheckedRecipeAndABlockPromptANewVersion(t *testing.T) {
	m := &cannedModel{replies: []string{`{"kind":"recipe","title":"Buyers who order again","purpose":"classify","unit":"customer",
		"blocks":{"target":{"label":"repurchase","horizonDays":90},"select":{"rule":"top_n","n":50},"send":{"kind":"list_only"}},"notFilled":["the send time"]}`}}
	g := newPromptRig(m)
	ctx := context.Background()
	prompt := "Pick the devices of buyers who will order again in 90 days"
	out, err := g.s.CreateRecipe(ctx, gen.CreateRecipeRequestObject{Id: "shop_orders", Body: &gen.RecipeCreate{Prompt: &prompt}})
	saved, _ := out.(gen.CreateRecipe200JSONResponse)
	if err != nil || !saved.Saved || saved.RecipeId == nil || *saved.Version != 1 || saved.NotFilled == nil || (*saved.NotFilled)[0] != "the send time" {
		t.Fatalf("%+v %v", out, err)
	}
	words := *saved.Words
	if words[0].Block != "unit" || !strings.Contains(words[0].Sentence, "no device id") {
		t.Fatalf("%+v", words)
	}
	v, err := g.store.GetVersion(ctx, *saved.RecipeId, 1)
	if err != nil || v.MadeHow != "prompt" {
		t.Fatalf("%+v %v", v, err)
	}
	m.replies = []string{`{"kind":"block","settings":{"rule":"top_n","n":200}}`}
	block := "take the top 200 instead"
	got, err := g.s.ProposeRecipeBlock(ctx, gen.ProposeRecipeBlockRequestObject{Id: "shop_orders", Rid: *saved.RecipeId, Block: gen.RecipeBlock("select"),
		Body: &gen.RecipeBlockProposal{Prompt: &block}})
	next, _ := got.(gen.ProposeRecipeBlock200JSONResponse)
	if err != nil || !next.Saved || *next.Version != 2 {
		t.Fatalf("%+v %v", got, err)
	}
	r, _ := g.store.GetVersion(ctx, *saved.RecipeId, 2)
	if rec, _ := r.Recipe(); r.MadeHow != "prompt" || r.From != 1 || rec.Block("select").Source != mr.SourcePrompt || !strings.Contains(string(rec.Block("select").Settings), "200") {
		t.Fatalf("%+v", r)
	}
	if _, err := g.store.GetLive(ctx, *saved.RecipeId); err == nil {
		t.Fatal("a prompt recipe went live before a person accepted it")
	}
}

func TestARefusedPromptSavesNothingAndSaysWhy(t *testing.T) {
	m := &cannedModel{replies: []string{`{"kind":"cannot","reason":"no prediction is asked"}`}}
	g := newPromptRig(m)
	ctx := context.Background()
	for _, prompt := range []string{"select * from shop_orders", "what is the weather"} {
		out, err := g.s.CreateRecipe(ctx, gen.CreateRecipeRequestObject{Id: "shop_orders", Body: &gen.RecipeCreate{Prompt: &prompt}})
		saved, _ := out.(gen.CreateRecipe200JSONResponse)
		if err != nil || saved.Saved || len(saved.Problems) != 1 || saved.Problems[0].Field != "prompt" || !strings.HasPrefix(saved.Problems[0].Reason, "CEAP could not turn this into a recipe") {
			t.Fatalf("%q: %+v %v", prompt, out, err)
		}
	}
	if m.calls != 1 {
		t.Fatalf("%d model calls; the SQL prompt must cost none", m.calls)
	}
	if list, _ := g.store.List(ctx, "shop_orders"); len(list) != 0 {
		t.Fatalf("%+v", list)
	}
}
