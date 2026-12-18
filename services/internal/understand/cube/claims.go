package cube

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	claimHigh    = regexp.MustCompile(`(?i)\b(largest|biggest|greatest|highest|most|top)\b`)
	claimLow     = regexp.MustCompile(`(?i)\b(smallest|least|lowest|fewest)\b`)
	claimMore    = regexp.MustCompile(`(?i)\b(more|higher|larger|bigger|greater) than\b`)
	claimLess    = regexp.MustCompile(`(?i)\b(less|lower|smaller|fewer) than\b`)
	claimBound   = regexp.MustCompile(`(?i)\bat (most|least)\b`)
	groupEnd     = regexp.MustCompile(`_\d+$`)
	groupStart   = regexp.MustCompile(`^(hi|lo|top|low|high)_`)
	sentenceStop = regexp.MustCompile(`[.;:!?](\s|$)`)
	claimFall    = regexp.MustCompile(`(?i)^\s+(drop|fall|decline|loss|cut|slowdown)`)
)

// CheckClaims refuses a text whose superlative or comparison contradicts the numbers map: "the largest" names a
// number that another number of its group passes, or "more than" puts a smaller number ahead of a larger one. A group
// is the numbers whose names differ only by an index or a hi/lo prefix, such as amount_0 and amount_1.
func CheckClaims(text string, n map[string]float64) error {
	for _, s := range sentenceStop.Split(text, -1) {
		if err := checkSentence(claimBound.ReplaceAllString(s, "at bound"), n); err != nil {
			return err
		}
	}
	return nil
}

func checkSentence(s string, n map[string]float64) error {
	var errs []error
	for _, m := range claimHigh.FindAllStringIndex(s, -1) {
		errs = append(errs, checkSuper(s, m, n, !claimFall.MatchString(s[m[1]:])))
	}
	for _, m := range claimLow.FindAllStringIndex(s, -1) {
		errs = append(errs, checkSuper(s, m, n, false))
	}
	for _, m := range claimMore.FindAllStringIndex(s, -1) {
		errs = append(errs, checkCompare(s, m, n, true))
	}
	for _, m := range claimLess.FindAllStringIndex(s, -1) {
		errs = append(errs, checkCompare(s, m, n, false))
	}
	return errors.Join(errs...)
}

type claimNumber struct {
	at    int
	value float64
	text  string
}

func sentenceNumbers(s string) []claimNumber {
	var out []claimNumber
	for _, ix := range groundNumber.FindAllStringIndex(s, -1) {
		tok := s[ix[0]:ix[1]]
		if v, err := strconv.ParseFloat(strings.ReplaceAll(tok, ",", ""), 64); err == nil {
			out = append(out, claimNumber{at: ix[0], value: v, text: tok})
		}
	}
	return out
}

// checkSuper reads the number a superlative names: the first number after the word in its sentence, else the last one
// before it.
func checkSuper(s string, at []int, n map[string]float64, high bool) error {
	nums := sentenceNumbers(s)
	var named *claimNumber
	for i := range nums {
		if nums[i].at >= at[1] {
			named = &nums[i]
			break
		}
	}
	if named == nil {
		for i := range nums {
			if nums[i].at < at[0] {
				named = &nums[i]
			}
		}
	}
	if named == nil {
		return nil
	}
	if beaten(named.value, n, high) {
		return fmt.Errorf("the phrasing calls %s %q, but another number of its group passes it", named.text, strings.ToLower(s[at[0]:at[1]]))
	}
	return nil
}

// checkCompare reads "A more than B" as the last number before the words against the first after; numbers of
// different groups, such as a share and a row floor, are not compared.
func checkCompare(s string, at []int, n map[string]float64, more bool) error {
	var before, after *claimNumber
	nums := sentenceNumbers(s)
	for i := range nums {
		switch {
		case nums[i].at < at[0]:
			before = &nums[i]
		case after == nil:
			after = &nums[i]
		}
	}
	if before == nil || after == nil || !sameGroup(before.value, after.value, n) {
		return nil
	}
	if (more && before.value < after.value) || (!more && before.value > after.value) {
		return fmt.Errorf("the phrasing says %s is %q %s, and the numbers say otherwise", before.text, strings.ToLower(s[at[0]:at[1]]), after.text)
	}
	return nil
}

func numberGroup(name string) string {
	return groupStart.ReplaceAllString(groupEnd.ReplaceAllString(name, ""), "")
}

func namesOf(v float64, n map[string]float64) []string {
	var out []string
	for k, x := range n {
		if x == v || (x < 0 && -x == v) {
			out = append(out, k)
		}
	}
	return out
}

// beaten is whether every name that holds v has a group member past it, so no reading of v makes the claim true.
func beaten(v float64, n map[string]float64, high bool) bool {
	names := namesOf(v, n)
	if len(names) == 0 {
		return false
	}
	for _, k := range names {
		g, x, passed, peers := numberGroup(k), n[k], false, 0
		for o, y := range n {
			if o == k || numberGroup(o) != g {
				continue
			}
			peers++
			passed = passed || (high && y > x) || (!high && y < x)
		}
		if peers == 0 || !passed {
			return false
		}
	}
	return true
}

func sameGroup(a, b float64, n map[string]float64) bool {
	for _, x := range namesOf(a, n) {
		for _, y := range namesOf(b, n) {
			if x != y && numberGroup(x) == numberGroup(y) {
				return true
			}
		}
	}
	return false
}
