package writeup

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/personal"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	CheckPlaceholder = "placeholder"
	CheckDigit       = "digit"
	CheckDirection   = "direction"
	CheckClaims      = "claims"
	CheckKeep        = "keep"
	CheckID          = "id"
	CheckCause       = "cause"
	CheckFee         = "fee"
	CheckOneFact     = "one_fact"
	CheckPlaybook    = "playbook"
	CheckGroup       = "small_group"
	CheckBudget      = "budget"
	CheckPersonal    = "personal"
	CheckNewWord     = "new_word"
	CheckBrackets    = "brackets"
	CheckPlain       = "plain_words"
	CheckListItems   = "list_items"
	CheckStutter     = "stutter"
)

var (
	anyBraces    = regexp.MustCompile(`\{[^{}]*\}`)
	placeholder  = regexp.MustCompile(`^\{([a-z0-9]+)\.([a-z0-9]+)\}$`)
	idWord       = regexp.MustCompile(`\b(ds_\w+|\w+_\w+)\b`)
	playbookWord = regexp.MustCompile(`(?i)\b(industry|practices?|often|commonly|typically|usually|elsewhere)\b`)
	numberToken  = regexp.MustCompile(`\d[\d,]*(?:\.\d+)?`)
)

// Rendered is one item after its placeholders are filled, with the checks it failed.
type Rendered struct {
	Facts    []string `json:"facts"`
	Text     string   `json:"text"`
	Failed   []string `json:"failed,omitempty"`
	NewWords []string `json:"newWords,omitempty"`
}

// render fills the placeholders of one reply item with the cited facts' slot phrases and checks the text. The digit,
// placeholder and direction checks read the reply before it is filled; the rest read the filled text.
// articleOnName is an article the linking words put before CEAP's own name, as in "The CEAP cannot separate".
var articleOnName = regexp.MustCompile(`\b[Tt]he CEAP\b`)

func render(text string, facts map[string]*Fact, feePolicy bool) Rendered {
	r := Rendered{Text: text}
	filled, cited, failed := fill(text, facts)
	filled = articleOnName.ReplaceAllString(filled, "CEAP")
	r.Text, r.Facts = filled, cited
	if strings.ContainsAny(anyBraces.ReplaceAllString(text, ""), "{}") {
		failed = append(failed, CheckPlaceholder)
	}
	if danglingArticle.MatchString(filled) {
		failed = append(failed, CheckPlaceholder)
	}
	if anyDigitOutside(text) {
		failed = append(failed, CheckDigit)
	}
	words := anyBraces.ReplaceAllString(text, "")
	if directionWords.MatchString(words) {
		failed = append(failed, CheckDirection)
	}
	if playbookWord.MatchString(words) && !slices.ContainsFunc(factsOf(cited, facts), func(f *Fact) bool { return f.Source != nil }) {
		failed = append(failed, CheckPlaybook)
	}
	if r.NewWords = newWords(words, factsOf(cited, facts)); len(r.NewWords) > 0 {
		failed = append(failed, CheckNewWord)
	}
	if len(cited) != 1 {
		failed = append(failed, CheckOneFact)
	}
	if stutters(text, facts) {
		failed = append(failed, CheckStutter)
	}
	failed = append(failed, checkFilled(filled, factsOf(cited, facts), feePolicy)...)
	r.Failed = unique(failed)
	return r
}

var (
	wordBefore = regexp.MustCompile(`([A-Za-z]+)\s+(\{[^{}]*\})`)
	wordAfter  = regexp.MustCompile(`(\{[^{}]*\})\s+([A-Za-z]+)`)
)

// stutters says whether a word the writer put next to a placeholder repeats one of the slot's own words at that edge,
// for any fact: "Rain on {fell on 121}" reads "Rain on fell on 121", a slot read out of its own order.
func stutters(text string, facts map[string]*Fact) bool {
	edge := func(phrase string, first bool) []string {
		w := strings.Fields(strings.ToLower(phrase))
		if first {
			return w[:min(2, len(w))]
		}
		return w[max(0, len(w)-2):]
	}
	for _, m := range wordBefore.FindAllStringSubmatch(text, -1) {
		if phrase, _, ok := lookup(m[2], facts); ok && slices.Contains(edge(phrase, true), strings.ToLower(m[1])) {
			return true
		}
	}
	for _, m := range wordAfter.FindAllStringSubmatch(text, -1) {
		if phrase, _, ok := lookup(m[1], facts); ok && slices.Contains(edge(phrase, false), strings.ToLower(m[2])) {
			return true
		}
	}
	return false
}

var danglingArticle = regexp.MustCompile(`(?i)\b(the|a|an)\s*[.,;:!?]`)

func anyDigitOutside(text string) bool {
	return hasDigit.MatchString(anyBraces.ReplaceAllString(text, ""))
}

// fill puts each slot phrase in its placeholder. An unknown or repeated placeholder, or a cited fact whose slot is
// missing, fails the placeholder check.
func fill(text string, facts map[string]*Fact) (out string, cited, failed []string) {
	seen := map[string]bool{}
	out = anyBraces.ReplaceAllStringFunc(text, func(m string) string {
		phrase, fact, ok := lookup(m, facts)
		if !ok || seen[m] {
			failed = append(failed, CheckPlaceholder)
			return m
		}
		seen[m] = true
		if !slices.Contains(cited, fact) {
			cited = append(cited, fact)
		}
		return phrase
	})
	for _, id := range cited {
		for _, s := range facts[id].Slots {
			if !seen["{"+s.Name+"}"] {
				failed = append(failed, CheckPlaceholder)
			}
		}
	}
	return out, cited, failed
}

func lookup(m string, facts map[string]*Fact) (phrase, fact string, ok bool) {
	p := placeholder.FindStringSubmatch(m)
	if len(p) < 3 || facts[p[1]] == nil {
		return "", "", false
	}
	i := slices.IndexFunc(facts[p[1]].Slots, func(s Slot) bool { return s.Name == p[1]+"."+p[2] })
	if i < 0 {
		return "", "", false
	}
	return facts[p[1]].Slots[i].Phrase, p[1], true
}

func factsOf(ids []string, facts map[string]*Fact) []*Fact {
	out := make([]*Fact, 0, len(ids))
	for _, id := range ids {
		out = append(out, facts[id])
	}
	return out
}

// checkFilled runs the checks that read a filled text: claims, keep-words, ids, cause, fee and playbook words, small
// personal groups and personal values.
func checkFilled(text string, cited []*Fact, feePolicy bool) []string {
	var failed []string
	numbers := slotNumbers(cited)
	if cube.Grounded(text, numbers) != nil || cube.CheckClaims(text, numbers) != nil || doubleSign.MatchString(text) {
		failed = append(failed, CheckClaims)
	}
	low := strings.ToLower(text)
	for _, f := range cited {
		failed = append(failed, factChecks(low, f, feePolicy)...)
	}
	if idWord.MatchString(text) {
		failed = append(failed, CheckID)
	}
	if causeWords.MatchString(withoutKept(low, cited)) && !slices.ContainsFunc(cited, func(f *Fact) bool { return f.Strength == StrengthProven }) {
		failed = append(failed, CheckCause)
	}
	if _, found := personal.FindInText(text); found {
		failed = append(failed, CheckPersonal)
	}
	if strings.Count(text, "(") != strings.Count(text, ")") {
		failed = append(failed, CheckBrackets)
	}
	if UnplainWords(text, false) != "" {
		failed = append(failed, CheckPlain)
	}
	if bareItems(text) > bareOf(cited) {
		failed = append(failed, CheckListItems)
	}
	return failed
}

var itemWord = regexp.MustCompile(`[A-Za-z]{2,}`)

// bareItems counts the items of a line's list, after its colon, that hold a number but no word, such as "7.6%" cut
// from "7.6% at tenure 13-24": a value that lost the label saying what it is.
func bareItems(text string) int {
	_, list, ok := strings.Cut(text, ": ")
	if !ok {
		return 0
	}
	n := 0
	for _, item := range strings.Split(strings.ReplaceAll(list, "; ", ", "), ", ") {
		if hasDigit.MatchString(item) && !itemWord.MatchString(item) {
			n++
		}
	}
	return n
}

// bareOf is the most bare list items any cited fact's own text holds, so a rewording may keep a fact's shape but not
// strip labels the fact gave.
func bareOf(cited []*Fact) int {
	most := 0
	for _, f := range cited {
		most = max(most, bareItems(f.Text))
	}
	return most
}

func factChecks(low string, f *Fact, feePolicy bool) []string {
	var failed []string
	for _, k := range f.Keep {
		if !strings.Contains(low, k) {
			failed = append(failed, CheckKeep)
		}
	}
	if f.Action != nil && riderFacing(f.Action) && !feePolicy && feeWords.MatchString(low) {
		failed = append(failed, CheckFee)
	}
	if f.Personal && f.Group < minGroup && strings.Contains(low, "of them") {
		failed = append(failed, CheckGroup)
	}
	return failed
}

func riderFacing(a *Action) bool {
	return a.Riders || (a.Kind == "guidance" || a.Kind == "ask") && a.Lever != leverSetPrice
}

// withoutKept is a text without its keep-words and the quotes of its sources, so that "effect unknown" or a quoted
// source line is not read as a cause or a playbook claim.
func withoutKept(low string, cited []*Fact) string {
	for _, f := range cited {
		for _, k := range f.Keep {
			low = strings.ReplaceAll(low, k, " ")
		}
		if f.Source != nil && f.Source.Quote != "" {
			low = strings.ReplaceAll(low, strings.ToLower(f.Source.Quote), " ")
		}
	}
	return low
}

// slotNumbers are every number of the cited facts' slot phrases, so a filled text can name only those.
func slotNumbers(cited []*Fact) map[string]float64 {
	out := map[string]float64{}
	for _, f := range cited {
		for _, s := range f.Slots {
			for i, tok := range numberToken.FindAllString(s.Phrase, -1) {
				if v, err := strconv.ParseFloat(strings.ReplaceAll(tok, ",", ""), 64); err == nil {
					out[fmt.Sprintf("%s.n%d", s.Name, i)] = v
				}
			}
		}
	}
	return out
}

func unique(in []string) []string {
	slices.Sort(in)
	return slices.Compact(in)
}
