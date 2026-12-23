package api

import (
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/pipeline"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

func TestModelsRowsWithOneTitleSayWhatDiffers(t *testing.T) {
	fam, one, two := "trips", 1, 2
	rows := []gen.ModelRow{
		{Ref: "recipe:a", Name: "Rides that tip", Family: &fam, Version: &one},
		{Ref: "recipe:b", Name: "Rides that tip", Family: &fam, Version: &one},
		{Ref: "recipe:c", Name: "Rides that tip", Family: &fam, Version: &two},
		{Ref: "tip@trips", Name: "Rides that tip", Family: &fam},
		{Ref: "recipe:d", Name: "Busy hours", Family: &fam, Version: &one},
	}
	if hits := sameTitleHits(rows); len(hits[fam]) != 1 {
		t.Fatalf("the check finds the rows with one title: %v", hits)
	}
	out := nameApart(rows)
	if len(out) != len(rows) {
		t.Fatalf("every model stays listed: %d of %d", len(out), len(rows))
	}
	if hits := sameTitleHits(out); len(hits[fam]) != 0 {
		t.Errorf("rows still alike after naming them apart: %v %v", hits, out)
	}
	if out[4].Name != "Busy hours" {
		t.Errorf("a title used once is left alone: %q", out[4].Name)
	}
}

func TestTheStateLineSaysAFailedFirstModelAsModelsDoes(t *testing.T) {
	r := mr.Recipe{Purpose: mr.PurposeClassify, Blocks: map[string]mr.Block{}}
	live := &gen.RecipeLive{RecipeVersion: 1}
	m := modelFacts{outcome: "label-pay-is_fraud", failed: "its first run did not pass its checks"}
	old := "Live, no model in use yet: no model has been learned for this data yet."
	if hits := stateHits(old, m); len(hits) != 1 || !strings.Contains(hits[0], "Models page") {
		t.Errorf("the check finds a state line Models contradicts: %v", hits)
	}
	state := stateWords(r, live, nil, m)
	if !strings.Contains(state, "did not pass") || len(stateHits(state, m)) != 0 {
		t.Errorf("state line %q, hits %v", state, stateHits(state, m))
	}
}

func TestADraftRecipesFlowsAreNotListedAsRunning(t *testing.T) {
	recipes := []pipeline.RecipeFlow{{ID: "r1", Title: "Draft", Draft: true}}
	draft := gen.Flow{Id: pipeline.RecipeFlowID(mr.FlowTrain, "r1"), Kind: "recipe_train", State: gen.FlowStateLive, Title: "Draft: learn"}
	if hits := flowHits(&draft, refusedFlows(recipes), draftFlows(recipes)); len(hits) != 1 {
		t.Errorf("a draft flow listed as live is a hit: %v", hits)
	}
	draft.State = gen.FlowStateProposed
	if hits := flowHits(&draft, refusedFlows(recipes), draftFlows(recipes)); len(hits) != 0 {
		t.Errorf("a draft flow listed as not running is fine: %v", hits)
	}
}

func TestALabelRecipePicksTheRowsOfItsLabelTable(t *testing.T) {
	s := &Server{}
	f := home.Family{ID: "pay", Nouns: map[string]string{"pay": "card payment"}, Labels: []business.Label{{Dataset: "pay", Column: "is_fraud"}}}
	r := mr.Recipe{Unit: mr.Unit{Kind: mr.UnitCustomer}, Blocks: map[string]mr.Block{mr.BlockTrain: {Settings: []byte(`{"model":"label-pay-is_fraud"}`)}}}
	if got := s.unitNoun(t.Context(), f, r); got != "card payments" {
		t.Errorf("a label recipe picks %q", got)
	}
	r.Blocks = map[string]mr.Block{}
	if got := s.unitNoun(t.Context(), f, r); got != "customers" {
		t.Errorf("a recipe with no family outcome picks %q", got)
	}
}

func TestAReasonSharedBySeveralStepsReadsOnce(t *testing.T) {
	why := "CEAP refused the last run: too few examples."
	other := "It waits for new data."
	step := func(name, reason string) gen.FlowStep {
		r := reason
		return gen.FlowStep{Name: name, State: gen.FlowStepStateRefused, Reason: &r, Text: &r}
	}
	fs := gen.Flows{Flows: []gen.Flow{{Title: "Churn: learn", Steps: []gen.FlowStep{step("Read the data", why), step("Train the model", why), step("Judge it", why), step("Store it", other)}}}}
	if hits := repeatedReasonHits(&fs.Flows[0]); len(hits) != 1 || !strings.Contains(hits[0], "3 times") {
		t.Fatalf("the check finds the repeated reason: %v", hits)
	}
	shareReasons(&fs)
	steps := fs.Flows[0].Steps
	if !strings.Contains(*steps[0].Reason, "This holds for 3 steps: Read the data, Train the model and Judge it.") {
		t.Errorf("the first step names the steps it covers: %q", *steps[0].Reason)
	}
	if *steps[1].Reason != "The same reason as Read the data." || *steps[3].Reason != other {
		t.Errorf("the other steps point to it, a reason said once stays: %q %q", *steps[1].Reason, *steps[3].Reason)
	}
	if hits := repeatedReasonHits(&fs.Flows[0]); len(hits) != 0 {
		t.Errorf("a shared reason read once is not a hit: %v", hits)
	}
}

func TestModelsRowsWithOneRefAreFoundAndRecipeRefsCarryTheirFamily(t *testing.T) {
	a, b := "nyc", "tlc"
	rows := []gen.ModelRow{{Ref: "tip", Name: "Tip", Family: &a}, {Ref: "tip", Name: "Tip", Family: &b}}
	if hits := sameRefHits(rows, a); len(hits) != 1 || !strings.Contains(hits[0], "2 times") {
		t.Errorf("one ref on two rows is a hit: %v", hits)
	}
	if familyRef("tip", a) != "tip@nyc" || familyRef("tip@tlc", a) != "tip@tlc" || familyRef("recipe:r", a) != "recipe:r" {
		t.Error("a pack ref gets its family once, and other refs stay")
	}
	rows[0].Ref, rows[1].Ref = familyRef("tip", a), familyRef("tip", b)
	if hits := sameRefHits(rows, a); len(hits) != 0 {
		t.Errorf("refs with their family read apart: %v", hits)
	}
}
