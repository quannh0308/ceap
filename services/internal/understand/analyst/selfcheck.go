package analyst

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// SelfCheckPrefix starts the reason of an idea CEAP's own consistency check took back.
const SelfCheckPrefix = "CEAP's own check found its verdict and its numbers disagree: "

var (
	ownChange = regexp.MustCompile(`went from (.+?) for (.+?) to (.+?) for (.+?) \(([+-]?\d+(?:\.\d+)?)%\)`)
	against   = regexp.MustCompile(`against ([+-]?\d+(?:\.\d+)?%)`)
	saysMoved = regexp.MustCompile(`\b(went (up|down)|it (rose|fell))\b`)
)

// Consistent is CEAP's own check of a run's ideas as a page shows them: a verdict, its reason and its numbers must
// agree, and two ideas that read the same numbers must not get opposite verdicts. It reads only the stored words and
// numbers, so it checks a record from any run, old or new. The result holds one line per idea that fails, by index.
func Consistent(items []Result) map[int]string {
	out := map[int]string{}
	first := map[string]int{}
	for i := range items {
		r := &items[i]
		if why := contradiction(r); why != "" {
			out[i] = why
			continue
		}
		if r.Verdict != VerdictHeld && r.Verdict != VerdictDidNotHold {
			continue
		}
		key := numbersOf(r.Text)
		if key == "" {
			continue
		}
		if j, ok := first[key]; ok && items[j].Verdict != r.Verdict {
			out[i] = fmt.Sprintf("it reads the same numbers as the idea %q, which %s", items[j].Claim, verdictWords(items[j].Verdict))
			continue
		}
		if _, ok := first[key]; !ok {
			first[key] = i
		}
	}
	return out
}

func verdictWords(v string) string {
	if v == VerdictHeld {
		return "held"
	}
	return "did not hold"
}

// numbersOf is the part of a finding that holds its measured numbers, without the measure's own name, so two ideas
// that read one series under two names are known as one.
func numbersOf(text string) string {
	var parts []string
	for _, m := range ownChange.FindAllStringSubmatch(text, -1) {
		parts = append(parts, strings.Join(m[1:], "|"))
	}
	for _, m := range against.FindAllStringSubmatch(text, -1) {
		parts = append(parts, m[1])
	}
	return strings.Join(parts, ";")
}

func contradiction(r *Result) string {
	m := ownChange.FindStringSubmatch(r.Text)
	if m == nil {
		return ""
	}
	own, err := strconv.ParseFloat(m[5], 64)
	if err != nil {
		return ""
	}
	switch r.Verdict {
	case VerdictHeld:
		return heldContradiction(r, own/100, m[1])
	case VerdictDidNotHold:
		return reasonContradiction(r.Reason, own/100)
	}
	return ""
}

// heldContradiction is why a held idea's own numbers do not bear it out: under its bar, moving against its claim's
// words, or a share claim shown as a count.
func heldContradiction(r *Result, own float64, first string) string {
	if r.MinEffect > 0 && math.Abs(r.Effect) < r.MinEffect {
		return fmt.Sprintf("it held, but its change of %s is under its %s bar", signedPct(r.Effect), pct(r.MinEffect))
	}
	if dir := claimDirection(r.Claim); dir != "" && !goes(own, dir) {
		return fmt.Sprintf("it held, but its claim says it should %s and %s", wanted(dir), moved(own))
	}
	if rateWords.MatchString(r.Claim) && !strings.Contains(first, "%") {
		return "it held, but its claim names a share or rate and its numbers are a count"
	}
	return ""
}

// reasonContradiction is why a reason's own direction words disagree with the numbers it explains.
func reasonContradiction(reason string, own float64) string {
	said := saysMoved.FindStringSubmatch(reason)
	if said == nil {
		return ""
	}
	up := said[2] == "up" || said[3] == "rose"
	if math.Abs(own) < still || (own > 0) != up {
		return fmt.Sprintf("its reason says %q, but its numbers moved %s", said[0], signedPct(own))
	}
	return ""
}

// takeBack turns every idea the consistency check fails into one that could not be checked, with the reason, so it
// is never counted as held or as did not hold.
func takeBack(items []Result) int {
	hits := Consistent(items)
	for i, why := range hits {
		items[i].Verdict, items[i].Reason, items[i].Novel = VerdictCannotCheck, SelfCheckPrefix+why, false
	}
	return len(hits)
}

// dropSameNumbers marks an idea that read exactly the numbers of an earlier idea as a repeat of it, so one series
// read under two names gets one verdict.
func dropSameNumbers(items []Result) {
	seen := map[string]string{}
	for i := range items {
		r := &items[i]
		key := numbersOf(r.Text)
		if key == "" || r.Verdict == VerdictCannotCheck {
			continue
		}
		if claim, ok := seen[key]; ok {
			r.Verdict, r.Reason, r.Novel = VerdictRepeat, fmt.Sprintf("it read the same numbers as the idea %q", claim), false
			continue
		}
		seen[key] = r.Claim
	}
}

// Review is CEAP's own check of every idea of one run before the record is written: an idea that read another's
// numbers is a repeat, and one whose verdict and numbers disagree is taken back. It returns how many it took back.
func Review(items []Result) int {
	dropSameNumbers(items)
	return takeBack(items)
}
