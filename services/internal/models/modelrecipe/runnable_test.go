package modelrecipe

import (
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/brain"
)

func noneStored(string, int) (string, error) { return "", ErrNotFound }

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
	if p := RunProblems(r, broken); !strings.Contains(p[0].Reason, "cannot be read: throttled") {
		t.Fatalf("a store error read as a block never saved: %v", p)
	}
}
