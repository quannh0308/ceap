package main

import (
	"encoding/json"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

func embedRecipe(inputs string) mr.Recipe {
	return mr.Recipe{RecipeID: "r-one", Family: "fam", Blocks: map[string]mr.Block{
		mr.BlockFeatures: {Source: "default", Version: 1, Settings: json.RawMessage(`{"inputs":` + inputs + `}`)},
	}}
}

func TestEmbedInputNamesEveryNonTabularColumnWithItsKind(t *testing.T) {
	r := embedRecipe(`[{"column":"photo","inputKind":"image"},{"column":"amount","inputKind":"tabular"},{"column":"note","inputKind":"text"}]`)
	in, err := embedInput(r, "run1-c1", "s3://b/export/")
	if err != nil {
		t.Fatal(err)
	}
	if in["columns"] != "note:text,photo:image" || in["family"] != "fam" || in["input"] != "s3://b/export/" || in["runId"] != "run1-c1" {
		t.Fatalf("input %v", in)
	}
}

func TestEmbedInputRefusesARecipeWithNothingToEmbed(t *testing.T) {
	if _, err := embedInput(embedRecipe(`[{"column":"amount","inputKind":"tabular"}]`), "r", "s3://b/x"); err == nil {
		t.Fatal("a tabular-only recipe was planned for embedding")
	}
	if _, err := embedInput(embedRecipe(`[{"column":"note","inputKind":"text"}]`), "r", ""); err == nil {
		t.Fatal("an embed task with no export was planned")
	}
}
