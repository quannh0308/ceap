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
func Chip(state, _ string) string {
	if state != RunPassed && state != "carried" {
		return state
	}
	return "Passed"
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
