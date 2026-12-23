package analyst

import (
	"fmt"
	"math"
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

// cubeShares name the counts a cube share can read by what they count: the outcome count counts the family's label.
var cubeShares = map[string]string{"card": "card", "cash": "cash", "rows": "", "clean_rows": ""}

// shareWords names what the numerator of a share measure counts: a cube count by its own word or the family's
// outcome, any other column by its words. "" when the numerator counts every row, so any claim names it.
func shareWords(measure, outcome string, column func(string) string) string {
	kind, args := shareArgs(measure)
	if kind != "share" {
		return ""
	}
	if w, ok := cubeShares[args]; ok {
		return w
	}
	if args == "outcome" {
		return outcome
	}
	return column(args)
}

func shareArgs(measure string) (kind, numerator string) {
	kind, rest, _ := strings.Cut(measure, ":")
	numerator, _, _ = strings.Cut(rest, "/")
	return kind, numerator
}

var wordRun = regexp.MustCompile(`[a-z]+`)

// filler are the words a column name carries that say nothing of what it counts.
var filler = map[string]bool{"is": true, "has": true, "the": true, "of": true, "flag": true, "count": true, "rows": true, "id": true}

// names says whether the claim names any word of what a share counts, by a common stem of 5 letters, so "fraud"
// names fraud_flag and "churn" names churned.
func names(claim, what string) bool {
	said := wordRun.FindAllString(strings.ToLower(claim), -1)
	for _, w := range wordRun.FindAllString(strings.ToLower(strings.ReplaceAll(what, "_", " ")), -1) {
		if filler[w] || len(w) < 3 {
			continue
		}
		stem := w[:min(5, len(w))]
		for _, s := range said {
			if strings.HasPrefix(s, stem) || (len(s) >= 3 && strings.HasPrefix(w, s)) {
				return true
			}
		}
	}
	return false
}

// shareUnnamed is why a share claim was not tested: its check read the share of a thing the claim never names, such
// as a fraud share read for a claim on the share of transfers. "" when every share it read is one the claim names.
func shareUnnamed(claim string, outs []Outcome) string {
	for i := range outs {
		if w := outs[i].ShareOf; w != "" && !names(claim, w) {
			return fmt.Sprintf("its check read the share of %s, which its claim does not name, so the claim was not tested", strings.ReplaceAll(w, "_", " "))
		}
	}
	return ""
}

// storedShares are the share words of a stored idea's plans, so an older run is read under the same rule.
func storedShares(r *Result, outcome string) []Outcome {
	var outs []Outcome
	for _, c := range r.Checks {
		if c.Plan == nil || len(c.Plan.Measures) == 0 {
			continue
		}
		w := shareWords(c.Plan.Measures[0].Measure, outcome, func(col string) string { return col })
		outs = append(outs, Outcome{ShareOf: w})
	}
	return outs
}

// columnWords names a plan's column by the words its table holds for it, else by its name.
func columnWords(t *askceap.Table, name string) string {
	if t != nil {
		if c, ok := t.Column(name); ok && c.Words != "" {
			return c.Words
		}
	}
	return name
}

var (
	goParse    = regexp.MustCompile(`(?::\s*)?strconv\.\w+: parsing "[^"]*": invalid syntax`)
	twoRefused = regexp.MustCompile(`(?i)\b(the plan is refused: )plan refused: `)
	unscaled   = regexp.MustCompile(`^the change of ([+-]?\d+(?:\.\d+)?)% is under the (\d+(?:\.\d+)?)% bar$`)
)

// PlainReason words a stored reason once, in plain words: an engine's parse error, a refusal said twice and a phrase
// said twice in a row read as one plain clause.
func PlainReason(reason string) string {
	r := twoRefused.ReplaceAllString(reason, "$1")
	r = strings.TrimSpace(goParse.ReplaceAllString(r, ""))
	return plain.Text(r)
}

// rescale reads an older did-not-hold verdict under today's bar rule: a year-on-year bar is scaled to the span the
// idea read. It rewrites the reason when the idea still falls under the scaled bar, and else says why the stored
// verdict is out of date.
func rescale(r *Result) string {
	m := unscaled.FindStringSubmatch(r.Reason)
	keys := ownChange.FindStringSubmatch(r.Text)
	if r.Verdict != VerdictDidNotHold || m == nil || keys == nil || r.MinEffect <= DefaultMinEffect {
		return ""
	}
	o := Outcome{FirstAt: keys[2], LastAt: keys[4]}
	bar := scaleBar(r.MinEffect, true, &o)
	if !bar.scaled {
		return ""
	}
	if math.Abs(r.Effect) < bar.value {
		r.Reason, r.MinEffect = bar.under(r.Effect), bar.value
		return ""
	}
	return fmt.Sprintf("an older run judged it on a %s bar; today's bar for %s is %s, so it is judged again on the next run",
		pct(r.MinEffect), monthWords(bar.months), pct(bar.value))
}

// Recheck is CEAP's own check of a stored run's ideas under today's rules, so an older run reads as a new one would:
// every reason reads in plain words, a bar written unscaled is scaled to its span, a share claim read on the share of
// a thing it does not name is taken back, two ideas on one set of numbers keep one verdict, and Consistent runs on
// what is left. outcome names what the family's outcome count counts. Every idea it takes back reads could not be
// checked, with the reason; it returns one line per such idea.
func Recheck(items []Result, outcome string) map[int]string {
	out := map[int]string{}
	for i := range items {
		r := &items[i]
		r.Reason = PlainReason(r.Reason)
		if r.Verdict == VerdictCannotCheck {
			continue
		}
		why := rescale(r)
		if why == "" && r.Verdict == VerdictHeld {
			why = shareUnnamed(r.Claim, storedShares(r, outcome))
		}
		if why != "" {
			out[i] = why
			r.Verdict, r.Reason, r.Novel = VerdictCannotCheck, SelfCheckPrefix+why, false
		}
	}
	dropSameNumbers(items)
	for i, why := range Consistent(items) {
		out[i] = why
		items[i].Verdict, items[i].Reason, items[i].Novel = VerdictCannotCheck, SelfCheckPrefix+why, false
	}
	return out
}
