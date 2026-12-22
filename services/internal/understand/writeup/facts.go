package writeup

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const (
	SectionLearnt   = "learnt"
	SectionSuggests = "suggests"
	SectionAnalysed = "analysed"
	minGroup        = 20
	maxItemWords    = 24
)

var (
	plainAside    = regexp.MustCompile(`\s*\([^()\d]*\)`)
	sentenceBreak = regexp.MustCompile(`[.!?]\s+`)
	personalGroup = regexp.MustCompile(`(?i)\b(\d[\d,]*) of [\d,]+ (cards|accounts|customers|subscribers|clients|cardholders|users)\b`)
	firstPercent  = regexp.MustCompile(`[-+]?\d[\d,]*(?:\.\d+)?%`)
)

// Fact is one stored, checked result a section may cite. Text is the code-written text it shows when Bedrock's words
// fail; Template is the same text with a placeholder per slot.
type Fact struct {
	ID       string         `json:"id"`
	Key      string         `json:"key"`
	Kind     string         `json:"kind"`
	Section  string         `json:"section"`
	Metric   string         `json:"metric,omitempty"`
	Text     string         `json:"text"`
	Base     string         `json:"-"`
	Template string         `json:"template"`
	Slots    []Slot         `json:"slots"`
	Keep     []string       `json:"keep,omitempty"`
	Strength string         `json:"strength"`
	Personal bool           `json:"personal,omitempty"`
	Group    int64          `json:"group,omitempty"`
	ReadAs   string         `json:"readAs,omitempty"`
	Link     string         `json:"link,omitempty"`
	Source   *Source        `json:"source,omitempty"`
	Practice *PracticeState `json:"practice,omitempty"`
	Score    float64        `json:"score"`
	Action   *Action        `json:"action,omitempty"`
}

// PracticeState is a practice's state on this data as a pair, with the price setter's name when it is not the owner.
type PracticeState struct {
	Data       string `json:"data"`
	Setter     string `json:"setter"`
	SetterName string `json:"setterName,omitempty"`
}

// Dropped is a stored fact the brief leaves out, with the check it failed.
type Dropped struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// newFact cuts a stored text to the part a brief item shows and cuts that part into slots.
func newFact(key, kind, section, stored string) Fact {
	f := Fact{Key: key, Kind: kind, Section: section, Strength: StrengthObserved, Keep: keepsOf(stored)}
	f.Text, f.Personal, f.Group = baseText(stored)
	if w := subjectWord(f.Text); w != "" && !slices.Contains(f.Keep, w) {
		f.Keep = append(f.Keep, w)
	}
	return f
}

var leadWords = map[string]bool{"the": true, "a": true, "an": true, "on": true, "in": true, "by": true, "of": true, "at": true,
	"this": true, "these": true, "it": true, "there": true, "no": true, "for": true, "from": true}

// subjectWord is the first word of a text when it names what the text is about, such as "extra" or "rides": Bedrock
// may reword around it but must not drop it.
func subjectWord(text string) string {
	first, _, _ := strings.Cut(strings.TrimSpace(text), " ")
	w := strings.ToLower(strings.Trim(first, "()[],;:.!?\"'"))
	if w == "" || leadWords[w] || hasDigit.MatchString(w) || directionWords.MatchString(w) {
		return ""
	}
	return w
}

func keepsOf(stored string) []string {
	var out []string
	low := strings.ToLower(stored)
	for _, k := range keepWords {
		if strings.Contains(low, k) {
			out = append(out, k)
		}
	}
	return out
}

// baseText keeps the first sentence with a number and every sentence with a keep word, without the asides that hold
// no number. A keep word sentence is a caveat of the sentence before it, so that sentence stays too: "This is taxi
// trip speed" never follows a sentence with no speed. A value about a small group of personal keys keeps only the clause that counts the group.
func baseText(stored string) (text string, personal bool, group int64) {
	sentences := splitSentences(plainAside.ReplaceAllString(stored, ""))
	if m := personalGroup.FindStringSubmatch(stored); m != nil {
		n, _ := strconv.ParseInt(strings.ReplaceAll(m[1], ",", ""), 10, 64)
		if n < minGroup {
			clause, _, _ := strings.Cut(sentences[0], ";")
			return strings.TrimSuffix(clause, ".") + ".", true, n
		}
	}
	var kept []string
	numbered := false
	at := -1
	for i, s := range sentences {
		switch {
		case len(keepsOf(s)) > 0:
			if i > 0 && at != i-1 && !hasDigit.MatchString(s) && hasDigit.MatchString(sentences[i-1]) {
				kept = append(kept, sentences[i-1])
			}
			kept, at = append(kept, s), i
		case !numbered && hasDigit.MatchString(s):
			kept, numbered, at = append(kept, shortClause(s)), true, i
		}
	}
	if len(kept) == 0 && len(sentences) > 0 {
		kept = sentences[:1]
	}
	return strings.Join(kept, " "), false, 0
}

func splitSentences(text string) []string {
	var out []string
	at := 0
	for _, ix := range sentenceBreak.FindAllStringIndex(text, -1) {
		out = append(out, strings.TrimSpace(text[at:ix[0]+1]))
		at = ix[1]
	}
	if rest := strings.TrimSpace(text[at:]); rest != "" {
		out = append(out, rest)
	}
	return out
}

// shortClause cuts a long sentence at its first semicolon.
func shortClause(s string) string {
	if wordCount(s) <= maxItemWords {
		return s
	}
	if clause, _, ok := strings.Cut(s, ";"); ok {
		if strings.Count(clause, "(") > strings.Count(clause, ")") {
			clause += ")"
		}
		return clause + "."
	}
	return s
}

// effectSize is the share a fact moves, from 0 to 0.5: its first percentage over 100.
func effectSize(text string) float64 {
	p := firstPercent.FindString(text)
	if p == "" {
		return 0
	}
	v, _ := strconv.ParseFloat(strings.NewReplacer(",", "", "%", "", "+", "").Replace(p), 64)
	return math.Min(math.Abs(v)/100, 0.5)
}

func rankWeight(rank int) float64 {
	if rank <= 0 {
		return 0
	}
	return math.Max(0, 1-0.1*float64(rank-1))
}

// aucLine is what a model's AUC lets the brief say about it.
func aucLine(auc float64) string {
	switch {
	case auc >= 0.99:
		return "Too good to trust before a leak check."
	case auc < 0.65:
		return "Weak: ranking only."
	}
	return ""
}

func fmtAUC(auc float64) string { return fmt.Sprintf("%.2f", auc) }
