package api

import (
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestTheStateCheckFlagsAModelTheFamilyDoesNotHave(t *testing.T) {
	claim := "Live: version 1, with the model CEAP learned for this data."
	for _, c := range []struct {
		m    modelFacts
		want string
	}{
		{modelFacts{outcome: "club_renewal", missing: "It needs a visits table with a visit date."}, "it needs a visits table"},
		{modelFacts{outcome: "club_renewal", refused: "the train window has 12 positives"}, "CEAP refused its last run: the train window has 12 positives"},
		{modelFacts{outcome: "club_renewal"}, "no model has been learned"},
		{modelFacts{outcome: "club_renewal", learned: true}, ""},
		{modelFacts{}, ""},
	} {
		got := strings.Join(stateHits(claim, c.m), " ")
		if c.want == "" && got != "" || !strings.Contains(got, c.want) {
			t.Errorf("stateHits(%+v) = %q, want %q", c.m, got, c.want)
		}
	}
}

func TestTheQualityListCheckFlagsACountNounAndLabelsThatReadTheSame(t *testing.T) {
	col := func(s string) *string { return &s }
	issues := []gen.QualityIssue{
		{Id: "recipe-fit-a", Label: "Recipe A cannot work", Count: 1, Unit: "problems"},
		{Id: "empty:t:x", Label: "Empty when gadget is not set, as expected.", Column: col("x"), Count: 4, Unit: "rows"},
		{Id: "empty:t:y", Label: "Empty when gadget is not set, as expected.", Column: col("y"), Count: 4, Unit: "rows"},
		{Id: "slow", Label: "One page was slow", Count: 1, Unit: "page"},
	}
	got := qualityListIssue("club", issues)
	if len(got) != 1 || !strings.Contains(got[0].Label, `counts 1 with the noun "problems"`) || !strings.Contains(got[0].Label, "2 issues read the same") || strings.Contains(got[0].Label, "slow") {
		t.Fatalf("qualityListIssue = %+v", got)
	}
	if qualityListIssue("club", issues[3:]) != nil {
		t.Error("a list that reads well has no issue")
	}
}

func TestThePipelineCheckFlagsARefusedRunNotShownRefused(t *testing.T) {
	flow := gen.Flow{Id: "recipe-train:club", Title: "Club renewal: learn", Kind: "recipe-train",
		Steps: []gen.FlowStep{{Name: "Read the data", State: gen.FlowStepStateNotStarted}}}
	refused := map[string]string{"recipe-train:club": "the train window has 12 positives"}
	if allRefused(&flow) {
		t.Fatal("a Not started step is not refused")
	}
	flow.Steps[0].State = gen.FlowStepStateRefused
	if !allRefused(&flow) || refused[flow.Id] == "" {
		t.Error("a step marked refused reads refused")
	}
}

func TestTheStateLineNamesAModelOnlyWhenTheFamilyHasOne(t *testing.T) {
	live := &gen.RecipeLive{RecipeVersion: 1}
	m := modelFacts{outcome: "club_renewal", refused: "the train window has 12 positives"}
	got := stateWords(mr.Recipe{}, live, nil, m)
	if got != "Live, no model in use yet: CEAP refused its last run: the train window has 12 positives." || len(stateHits(got, m)) != 0 {
		t.Errorf("stateWords = %q", got)
	}
	issues := tidyIssues([]gen.QualityIssue{{Label: "Recipe A", Count: 1, Unit: "problems"}, {Label: "B", Count: 2, Unit: "pages"},
		{Label: "Recipe C cannot work", Count: 1, Unit: "problems"}, {Label: "Recipe C cannot work", Count: 1, Unit: "problems"}})
	if len(issues) != 3 || issues[0].Unit != "problem" || issues[1].Unit != "pages" || issues[2].Count != 2 || qualityListIssue("club", issues) != nil {
		t.Errorf("count nouns %+v", issues)
	}
}
