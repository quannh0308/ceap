package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestTheBrainDropsTheFamilyCostGuessOnceAnOutcomeRan(t *testing.T) {
	guess := optionalText("not learned yet; one run costs about 1412.40 USD")
	passed := []gen.LearnedModel{{Name: "taxi-tip", Card: &gen.OutcomeCard{State: "passed"}}}
	if got := notSetUpReason(passed, guess); got != nil {
		t.Errorf("a model with a run keeps %q", *got)
	}
	refused := []gen.LearnedModel{{Name: "label-telco_subscribers-churned", Card: &gen.OutcomeCard{State: "refused", Reason: optionalText("the train window has 248 positives and 2,748 negatives; it needs 500 of each")}}}
	if got := notSetUpReason(refused, guess); got == nil || *got != "refused: too few positives; the train window has 248 positives and 2,748 negatives; it needs 500 of each" {
		t.Errorf("refused reads %v", got)
	}
	if got := notSetUpReason([]gen.LearnedModel{{Name: "label-x"}}, guess); got != guess {
		t.Errorf("no run keeps the guess, got %v", got)
	}
}
