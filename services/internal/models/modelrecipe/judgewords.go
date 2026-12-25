package modelrecipe

import (
	"fmt"
	"strings"
)

// ClassifyJudgeWords says a classify judge's result against every condition of its bar, each with its value and
// whether it passed, from the judge's own metrics: the AUC gap's low end, the top 10% gain and the calibration error,
// or for a rare outcome the PR-AUC and recall gaps, the calibration error against the base rate and the Brier skill.
func ClassifyJudgeWords(j map[string]any) string {
	parts := commonParts(j)
	if rare, _ := j["rare"].(bool); rare {
		parts = rareParts(j)
	}
	if len(parts) == 0 {
		return ""
	}
	s := strings.Join(parts, "; ")
	return strings.ToUpper(s[:1]) + s[1:] + "."
}

func judgeNumber(j map[string]any, k string) (float64, bool) {
	v, ok := j[k].(float64)
	return v, ok
}

func passWords(ok bool) string { return map[bool]string{true: "passed", false: "failed"}[ok] }

func rareParts(j map[string]any) []string {
	var parts []string
	if v, ok := judgeNumber(j, "pr_auc_low"); ok {
		parts = append(parts, fmt.Sprintf("it finds the rare outcome better than the rule, even at the cautious end of its range (PR-AUC gap %+.3f, needs above 0): %s", v, passWords(v > 0)))
	}
	if v, ok := judgeNumber(j, "recall_low"); ok {
		parts = append(parts, fmt.Sprintf("among the picks it can afford, it catches more of the outcome than the rule, even at the cautious end (recall gap %+.3f, needs above 0): %s", v, passWords(v > 0)))
	}
	if v, ok := judgeNumber(j, "calibration"); ok {
		base, _ := judgeNumber(j, "base_rate")
		parts = append(parts, fmt.Sprintf("the chances it gives match how often the outcome happened (calibration error %.3f, at most %.3f allowed): %s", v, base/5, passWords(v <= base/5)))
	}
	if v, ok := judgeNumber(j, "brier_skill_low"); ok {
		parts = append(parts, fmt.Sprintf("its chances are closer to what happened than the outcome's plain rate, even at the cautious end (Brier skill %+.3f, needs above 0): %s", v, passWords(v > 0)))
	}
	return parts
}

func commonParts(j map[string]any) []string {
	var parts []string
	auc, hasAUC := judgeNumber(j, "auc")
	rule, _ := judgeNumber(j, "rule_auc")
	if v, ok := judgeNumber(j, "auc_low"); ok && !hasAUC {
		parts = append(parts, fmt.Sprintf("it beats the rule even at the cautious end of its range (%+.3f): %s", v, passWords(v > 0)))
	} else if ok {
		parts = append(parts, fmt.Sprintf("it ranks %.0f of 100 pairs the right way round against the rule's %.0f, and still beats the rule at the cautious end of its range (%+.3f): %s",
			100*auc, 100*rule, v, passWords(v > 0)))
	}
	if v, ok := judgeNumber(j, "gain_at_top"); ok {
		parts = append(parts, fmt.Sprintf("its top 10%% holds %.0f%% more of the outcome than a random 10%%, and needs 10%%: %s", 100*v, passWords(v >= 0.10)))
	}
	if v, ok := judgeNumber(j, "calibration"); ok {
		parts = append(parts, fmt.Sprintf("the chances it gives match how often the outcome happened (calibration error %.3f, at most 0.05 allowed): %s", v, passWords(v <= 0.05)))
	}
	return parts
}
