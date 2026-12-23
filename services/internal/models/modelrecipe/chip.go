package modelrecipe

import "regexp"

// Verdicts a block's own output gives: how its result compares with its baseline, or whether its own check passed.
const (
	VerdictBeat   = "beat"
	VerdictLost   = "lost"
	VerdictPassed = "passed"
	VerdictFailed = "failed"
)

// Chip is the state chip a page shows for one finished block, by one rule for every page and for CEAP's own check of
// them: the chip says the block's own verdict, and a block with no verdict of its own says only that it ran.
func Chip(state, verdict string) string {
	if state != RunPassed && state != "carried" {
		return state
	}
	switch verdict {
	case VerdictBeat:
		return "Beat the baseline"
	case VerdictLost:
		return "Lost to the baseline"
	case VerdictPassed:
		return "Passed"
	case VerdictFailed:
		return "Did not pass"
	}
	return "Ran"
}

// VerdictOf is a block's verdict from its own output, by one rule for every block: the verdict it wrote against its
// baseline, else whether its own check passed, else none.
func VerdictOf(data map[string]any) string {
	if v, ok := data["verdict"].(string); ok && (v == VerdictBeat || v == VerdictLost) {
		return v
	}
	if passed, ok := data["passed"].(bool); ok {
		if passed {
			return VerdictPassed
		}
		return VerdictFailed
	}
	return ""
}

var (
	saysFailed = regexp.MustCompile(`(?i)\bdid not pass\b|\bcheck failed\b|: failed\b|^not judged\b|^refused\b`)
	saysLost   = regexp.MustCompile(`(?i)\bworse than the baseline\b|\bdid worse than\b`)
	saysWon    = regexp.MustCompile(`(?i)\b(passed|beat)\b`)
)

// ChipDisagrees says why a block's chip contradicts the block's own line: a chip that reads as a pass or a win beside
// a line that says the step failed or lost, for any block of any recipe.
func ChipDisagrees(chip, line string) string {
	if !saysWon.MatchString(chip) {
		return ""
	}
	switch {
	case saysLost.MatchString(line):
		return "its line says it did worse than the baseline"
	case saysFailed.MatchString(line):
		return "its line says it did not pass"
	}
	return ""
}
