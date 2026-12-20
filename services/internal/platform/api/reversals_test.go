package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

func TestANegativeFareCountsOnlyTheRowsWithNoReversalCode(t *testing.T) {
	rules := []cube.RuleCount{
		{Name: "reversal of fare amount", Kind: "reversal", Count: 110_923},
		{Name: "negative fare amount with no reversal code", Kind: "error", Count: 17_680},
		{Name: "reversal of tip amount", Kind: "reversal", Count: 2_520},
		{Name: "negative tip amount with no reversal code", Kind: "error", Count: 0},
	}
	failing := []check.Finding{
		{Kind: "non_negative", Column: "fare_amount", Failing: 128_603, Share: 0.000134},
		{Kind: "non_negative", Column: "tip_amount", Failing: 2_520, Share: 0.000003},
		{Kind: "non_negative", Column: "total_amount", Failing: 128_614},
	}
	got := splitReversals(failing, readReversals(rules))
	if len(got) != 2 || got[0].Failing != 17_680 || got[0].Reversed != 110_923 || got[1].Column != "total_amount" {
		t.Fatalf("the fare counts its 17,680 errors and the tip, all reversals, leaves: %+v", got)
	}
	if s := check.DescribeFinding(got[0], check.Context{RowNoun: "taxi ride"}); s != "17,680 taxi rides have a negative fare amount with no reversal code; 110,923 more are reversals, not errors." {
		t.Fatalf("sentence: %s", s)
	}
}

func TestAWeakSpecChampionNothingReadsIsNotUsed(t *testing.T) {
	auc := 0.581
	lm := gen.LearnedModel{Name: "taxi-tip", State: "champion", Card: &gen.OutcomeCard{Auc: &auc}}
	markUnread(&lm, nil)
	if lm.Use == nil || lm.Use.State != "not_used" || lm.Use.Text != "Not used: no action reads its scores yet, and it is weak (AUC 0.58), so it is for ranking only." {
		t.Fatalf("use %+v", lm.Use)
	}
	verdict, decider, _ := describeDatasetModel(&lm, "passed")
	if decider != "none" || verdict != "Not used: no action reads its scores yet, and it is weak (AUC 0.58), so it is for ranking only." {
		t.Fatalf("%s %s", verdict, decider)
	}
}

func TestTheTotalSplitsByTheScanAndARefundRuleLeavesItsNegativesOut(t *testing.T) {
	scanned := map[string][2]int64{"total amount": {110_939, 17_675}, "fare amount": {1, 1}}
	rules := []cube.RuleCount{
		{Name: "reversal of fare amount", Kind: "reversal", Count: 110_923},
		{Name: "negative fare amount with no reversal code", Kind: "error", Count: 17_680},
	}
	got := splitReversals([]check.Finding{{Kind: "non_negative", Column: "total_amount", Failing: 128_614, Share: 0.000134},
		{Kind: "non_negative", Column: "fare_amount", Failing: 128_603}}, mergeReversals(scanned, readReversals(rules)))
	if len(got) != 2 || got[0].Failing != 17_675 || got[0].Reversed != 110_939 || got[1].Failing != 17_680 {
		t.Fatalf("split %+v", got)
	}
	card := readReversals([]cube.RuleCount{{Name: "negative amount, likely a refund or reversal", Kind: "refund", Count: 1_240_477}})
	if left := splitReversals([]check.Finding{{Kind: "non_negative", Column: "amount", Failing: 1_240_477}}, card); len(left) != 0 {
		t.Fatalf("a refund rule's negatives are no error: %+v", left)
	}
}
