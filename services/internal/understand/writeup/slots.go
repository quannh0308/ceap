package writeup

import (
	"fmt"
	"regexp"
	"strings"
)

var (
	tokenRun   = regexp.MustCompile(`\S+`)
	hasDigit   = regexp.MustCompile(`\d`)
	unitWords  = map[string]bool{"%": true, "usd": true, "mph": true, "mm": true, "times": true, "gb": true, "mb": true, "utc": true}
	monthWords = map[string]bool{"jan": true, "feb": true, "mar": true, "apr": true, "may": true, "jun": true, "jul": true, "aug": true, "sep": true, "oct": true, "nov": true, "dec": true,
		"january": true, "february": true, "march": true, "april": true, "june": true, "july": true, "august": true, "september": true, "october": true, "november": true, "december": true}
	joinWords = map[string]bool{"from": true, "to": true, "in": true, "at": true, "of": true, "against": true, "and": true, "per": true, "on": true, "for": true, "a": true}
)

const (
	tokOther = iota
	tokNumber
	tokUnit
	tokJoin
	tokDirection
	tokValue
)

type token struct {
	start, end int
	kind       int
	raw        string
}

// Slot is one phrase of a fact that code wrote: a number with its unit, its direction and its time, or a direction
// word on its own. Bedrock sees only its placeholder.
type Slot struct {
	Name   string `json:"name"`
	Phrase string `json:"phrase"`
}

// slotted is a text cut into the words between its slots and the slots themselves.
type slotted struct {
	Template string
	Slots    []Slot
}

func tokenize(text string) []token {
	var out []token
	for _, ix := range tokenRun.FindAllStringIndex(text, -1) {
		t := token{start: ix[0], end: ix[1], kind: kindOf(text[ix[0]:ix[1]]), raw: text[ix[0]:ix[1]]}
		if t.kind == tokOther && valueWord(t.raw, len(out) == 0 || endsSentence(out[len(out)-1])) {
			t.kind = tokValue
		}
		out = append(out, t)
	}
	return out
}

var (
	capsWord  = regexp.MustCompile(`^[A-Z][A-Z_]+$`)
	titleWord = regexp.MustCompile(`^[A-Z][a-z]`)
)

// valueWord is a word that names a value of the data, such as TRANSFER, WARN or Online Transaction: a word in capitals,
// or a capitalised word inside a sentence.
func valueWord(raw string, first bool) bool {
	w := strings.Trim(raw, "()[],;:.!?\"'")
	return capsWord.MatchString(w) || !first && titleWord.MatchString(w)
}

func kindOf(raw string) int {
	w := strings.ToLower(strings.Trim(raw, "()[],;:.!?\"'"))
	switch {
	case hasDigit.MatchString(w):
		return tokNumber
	case unitWords[w] || monthWords[w]:
		return tokUnit
	case directionPart(w):
		return tokDirection
	case joinWords[w]:
		return tokJoin
	}
	return tokOther
}

// directionPart is a direction word, alone or as one part of a hyphenated word such as highest-rate.
func directionPart(w string) bool {
	for _, part := range strings.Split(w, "-") {
		if part != "" && directionWords.FindString(part) == part {
			return true
		}
	}
	return false
}

// cutSlots turns a code-written text into a template with a placeholder per slot. A slot starts at a number or a
// direction word and runs over numbers, units, months and joining words while a number or unit follows; a direction
// word with no number after it is a slot of its own, and so is a run of value words.
func cutSlots(fact, text string) slotted {
	toks := tokenize(text)
	var b strings.Builder
	var slots []Slot
	at := 0
	for i := 0; i < len(toks); {
		if toks[i].kind != tokNumber && toks[i].kind != tokDirection && toks[i].kind != tokValue && !monthBeforeNumber(toks, i) && quoteEnd(toks, i) < 0 {
			i++
			continue
		}
		last := spanEnd(toks, i)
		if toks[i].kind == tokValue {
			last = valueEnd(toks, i)
		}
		if q := quoteEnd(toks, i); q >= 0 {
			last = q
		}
		start, end := trimSpan(text, toks[i].start, toks[last].end)
		name := fmt.Sprintf("%s.s%d", fact, len(slots)+1)
		slots = append(slots, Slot{Name: name, Phrase: text[start:end]})
		b.WriteString(text[at:start] + "{" + name + "}")
		at, i = end, last+1
	}
	b.WriteString(text[at:])
	return slotted{Template: b.String(), Slots: slots}
}

// quoteEnd is the last word of a quoted name that starts at i, such as "busy here now", or -1.
func quoteEnd(toks []token, i int) int {
	if !strings.HasPrefix(toks[i].raw, `"`) {
		return -1
	}
	for j := i; j < len(toks); j++ {
		if strings.Contains(strings.TrimPrefix(toks[j].raw, `"`), `"`) || j > i && strings.Contains(toks[j].raw, `"`) {
			return j
		}
	}
	return -1
}

// valueEnd is the last word of a run of value words inside one sentence.
func valueEnd(toks []token, i int) int {
	j := i
	for j+1 < len(toks) && toks[j+1].kind == tokValue && !endsSentence(toks[j]) {
		j++
	}
	return j
}

func monthBeforeNumber(toks []token, i int) bool {
	return toks[i].kind == tokUnit && i+1 < len(toks) && toks[i+1].kind == tokNumber
}

// spanEnd is the last token of the slot that starts at i: the furthest number or unit reached through numbers, units,
// direction words and joining words, without crossing the end of a sentence.
func spanEnd(toks []token, i int) int {
	last := i
	for j := i; j < len(toks); j++ {
		k := toks[j].kind
		if k == tokOther || j > i && (endsSentence(toks[j-1]) || endsItem(toks[j-1])) {
			break
		}
		if k == tokNumber || k == tokUnit {
			last = j
		}
	}
	return last
}

var sentenceEnd = regexp.MustCompile(`[.;:!?]["')]*$`)

func endsSentence(t token) bool { return sentenceEnd.MatchString(t.raw) }

// endsItem is a token that closes one item of a list, as "(245)," does: a slot never runs into the next item, so a
// rewording cannot part a value from its label.
func endsItem(t token) bool { return strings.HasSuffix(t.raw, "),") }

func trimSpan(text string, start, end int) (from, to int) {
	for end > start && strings.ContainsRune(".,;:!?", rune(text[end-1])) {
		end--
	}
	if text[start] == '(' && !strings.Contains(text[start:end], ")") {
		start++
	}
	if text[end-1] == ')' && !strings.Contains(text[start:end-1], "(") {
		end--
	}
	return start, end
}
