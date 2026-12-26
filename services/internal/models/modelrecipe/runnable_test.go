package modelrecipe

import (
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/brain"
)

func noneStored(string, int) (string, error) { return "", ErrNotFound }

func TestABlockThatReadsAnOlderDataVersionIsRefusedWithBothVersions(t *testing.T) {
	r := Recipe{RecipeID: "late", Family: "shop", Table: "orders", Blocks: map[string]Block{
		BlockData:   defaultBlock(DataSettings{Key: []string{"id"}, Time: "at", Plan: &brain.Plan{Orders: &brain.Table{Dataset: "orders", Version: 2}, Lines: &brain.Table{Dataset: "lines", Version: 1}}}),
		BlockTarget: defaultBlock(TargetSettings{Label: LabelColumn, Table: "loans", Version: 1, Condition: "late = 1"}),
	}}
	current := func(table string) (int, error) {
		switch table {
		case "loans", "orders":
			return 2, nil
		case "lines":
			return 0, ErrNotFound
		}
		return 0, errors.New("throttled")
	}
	words := problemWords(PinProblems(r, current))
	for _, want := range []string{"the target block reads loans version 1, and the current data version of loans is 2; set version 2"} {
		if !strings.Contains(words, want) {
			t.Errorf("missing %q in %s", want, words)
		}
	}
	if strings.Contains(words, "orders") || strings.Contains(words, "lines") {
		t.Errorf("a pin on the current version, or on a table the store has no version of, was refused: %s", words)
	}
	if got := PinProblems(Recipe{Table: "orders", Blocks: map[string]Block{BlockTarget: defaultBlock(TargetSettings{Label: LabelColumn})}}, current); len(got) != 0 {
		t.Errorf("a block with no version pin was refused: %v", got)
	}
}

func TestRunProblemsAreTheRunsOwnChecksInWords(t *testing.T) {
	r := Recipe{RecipeID: "churn", Family: "telco", Table: "telco", Purpose: PurposeClassify, Blocks: map[string]Block{
		BlockData:     defaultBlock(DataSettings{Key: []string{"customer_id"}}),
		BlockFeatures: {Source: SourcePrompt, Version: 1, Settings: rawSettings(FeatureSettings{Numbers: []string{"tenure"}})},
		BlockTarget:   {Source: SourcePrompt, Version: 1, Settings: rawSettings(TargetSettings{Label: LabelColumn, Table: "telco", Version: 1, Condition: "churn = 'Yes'"})},
		BlockTrain:    defaultBlock(TrainSettings{Model: "churn"}),
	}}
	words := problemWords(RunProblems(r, noneStored))
	if !strings.Contains(words, "version 1 of the features block was never saved") || !strings.Contains(words, "version 1 of the target block was never saved") {
		t.Fatalf("an unstored block version passed: %s", words)
	}
	saving := RunProblems(r, SavedContracts(r, noneStored))
	if len(saving) != 1 || saving[0].Reason != (brain.Spec{}).CheckShape() || !strings.Contains(saving[0].Reason, "no time column") {
		t.Fatalf("the blocks this save stores still count as missing, or the time column went unchecked: %v", saving)
	}
	if got := StoredBlocks(r); len(got) != 2 || got[0].Block != BlockFeatures || got[0].Contract == "" || got[1].Block != BlockTarget {
		t.Fatalf("%+v", got)
	}
	broken := func(string, int) (string, error) { return "", errors.New("throttled") }
	if p := RunProblems(r, broken); !strings.Contains(p[0].Reason, "cannot be read: AWS asked CEAP to slow down") || strings.Contains(p[0].Reason, "throttled") {
		t.Fatalf("a store error read as a block never saved: %v", p)
	}
}
