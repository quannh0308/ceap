package personal

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"sort"
	"strings"
)

//go:embed patterns.json
var patternsFile []byte

type textRule struct {
	Kind  string `json:"kind"`
	Find  string `json:"find"`
	Group int    `json:"group"`
	Check string `json:"check"`
	re    *regexp.Regexp
}

type patterns struct {
	Text       []textRule `json:"text"`
	CardGroups string     `json:"cardGroups"`
	Mask       string     `json:"mask"`
}

// Match is one personal value found in a text: its kind and its byte span.
type Match struct {
	Kind  string `json:"kind"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

var (
	rules      = readPatterns()
	cardGroups = regexp.MustCompile(rules.CardGroups)
)

func readPatterns() patterns {
	var p patterns
	if err := json.Unmarshal(patternsFile, &p); err != nil {
		panic("personal patterns.json: " + err.Error())
	}
	for i := range p.Text {
		p.Text[i].re = regexp.MustCompile(p.Text[i].Find)
	}
	return p
}

// FindInText says whether a text holds a personal value, and the kind of the first rule that finds one.
func FindInText(text string) (kind string, found bool) {
	for _, r := range rules.Text {
		if m := r.findAll(text); len(m) > 0 {
			return m[0].Kind, true
		}
	}
	return "", false
}

// FindAllInText lists every personal value in a text, in order, with overlaps kept to the first rule's match.
func FindAllInText(text string) []Match {
	var all []Match
	for _, r := range rules.Text {
		for _, m := range r.findAll(text) {
			if !overlapsAny(all, m) {
				all = append(all, m)
			}
		}
	}
	sort.Slice(all, func(i, j int) bool { return all[i].Start < all[j].Start })
	return all
}

// MaskText replaces each personal value with its mask, so the rest of the text can still be used.
func MaskText(text string) (string, []Match) {
	found := FindAllInText(text)
	var b strings.Builder
	last := 0
	for _, m := range found {
		b.WriteString(text[last:m.Start])
		b.WriteString(strings.ReplaceAll(rules.Mask, "{kind}", m.Kind))
		last = m.End
	}
	b.WriteString(text[last:])
	return b.String(), found
}

func (r textRule) findAll(text string) []Match {
	var out []Match
	for _, idx := range r.re.FindAllStringSubmatchIndex(text, -1) {
		s, e := idx[2*r.Group], idx[2*r.Group+1]
		if s < 0 {
			continue
		}
		if kind, ok := r.keep(text[s:e]); ok {
			out = append(out, Match{Kind: kind, Start: s, End: e})
		}
	}
	return out
}

func (r textRule) keep(v string) (string, bool) {
	switch r.Check {
	case "iban":
		return r.Kind, IsIBAN(v)
	case "number":
		return matchNumber(v)
	default:
		return r.Kind, true
	}
}

func overlapsAny(all []Match, m Match) bool {
	for _, a := range all {
		if m.Start < a.End && a.Start < m.End {
			return true
		}
	}
	return false
}

func matchNumber(v string) (string, bool) {
	plain := keepDigits(v) == v
	switch {
	case (plain || cardGroups.MatchString(v)) && IsCard(v):
		return "card_number", true
	case IsPhone(v):
		return "phone", true
	case plain && IsCitizenID(v):
		return "citizen_id", true
	}
	return "", false
}
