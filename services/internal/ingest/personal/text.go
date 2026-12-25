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
	Text       []textRule  `json:"text"`
	CardGroups string      `json:"cardGroups"`
	Mask       string      `json:"mask"`
	Phone      phoneShapes `json:"phone"`
}

// phoneShapes is the general rule for a phone written in any country's form, read from patterns.json.
type phoneShapes struct {
	International lengthRule `json:"international"`
	DialOut       lengthRule `json:"dialOut"`
	Trunk         trunkRule  `json:"trunk"`
	Grouped       groupRule  `json:"grouped"`
	Fraction      string     `json:"fraction"`
	fraction      *regexp.Regexp
	NotPhone      []string `json:"notPhone"`
	DropGroups    int      `json:"dropGroups"`
	notPhone      []*regexp.Regexp
}

type lengthRule struct {
	Prefix    string `json:"prefix"`
	MinDigits int    `json:"minDigits"`
	MaxDigits int    `json:"maxDigits"`
}

type trunkRule struct {
	lengthRule
	PlainMinDigits int `json:"plainMinDigits"`
	PlainMaxDigits int `json:"plainMaxDigits"`
}

type groupRule struct {
	MinDigits      int    `json:"minDigits"`
	MaxDigits      int    `json:"maxDigits"`
	MinGroups      int    `json:"minGroups"`
	MaxGroups      int    `json:"maxGroups"`
	MinGroupDigits int    `json:"minGroupDigits"`
	MaxGroupDigits int    `json:"maxGroupDigits"`
	FirstDigits    string `json:"firstDigits"`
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
	p.Phone.fraction = regexp.MustCompile(p.Phone.Fraction)
	for _, n := range p.Phone.NotPhone {
		p.Phone.notPhone = append(p.Phone.notPhone, regexp.MustCompile(n))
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
	for pos := 0; pos < len(text); {
		idx := r.re.FindStringSubmatchIndex(text[pos:])
		if idx == nil {
			break
		}
		s, e := pos+idx[2*r.Group], pos+idx[2*r.Group+1]
		next := max(e, pos+idx[0]+1)
		if idx[2*r.Group] >= 0 {
			if kind, ks, ke, ok := r.keepPart(text[s:e]); ok && r.standsAlone(text, kind, s+ks, s+ke) {
				out = append(out, Match{Kind: kind, Start: s + ks, End: s + ke})
			}
		} else {
			next = pos + idx[1]
		}
		pos = next
	}
	return out
}

// keepPart tries the whole candidate, then the candidate without up to dropGroups space-separated groups at its front
// or its back, or without a trailing 1-2 digit fraction, so a phone next to another number is still found; such a
// part counts only as a phone. It returns the kept part's span in the candidate.
func (r textRule) keepPart(v string) (kind string, start, end int, ok bool) {
	for i, p := range candidateParts(v, rules.Phone.DropGroups) {
		if r.Check != "number" && i > 0 {
			break
		}
		part := v[p[0]:p[1]]
		if i > 0 {
			if !looksLikeDate(part) && (IsPhone(part) || IsPhoneShape(part)) {
				return "phone", p[0], p[1], true
			}
			continue
		}
		if kind, ok := r.keep(part); ok {
			return kind, p[0], p[1], true
		}
	}
	return "", 0, 0, false
}

// candidateParts are the whole value, then the value less 1..n groups at the front, then at the back, in that order.
func candidateParts(v string, n int) [][2]int {
	spaces := []int{}
	for i := 0; i < len(v); i++ {
		if v[i] == ' ' {
			spaces = append(spaces, i)
		}
	}
	parts := [][2]int{{0, len(v)}}
	for k := 1; k <= n && k <= len(spaces); k++ {
		parts = append(parts, [2]int{spaces[k-1] + 1, len(v)}, [2]int{0, spaces[len(spaces)-k]})
	}
	if loc := rules.Phone.fraction.FindStringIndex(v); loc != nil {
		parts = append(parts, [2]int{0, loc[0]})
	}
	return parts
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

// standsAlone says whether a found number may count where it touches letters. With a letter on both sides it is part of
// an ID such as a hash; with a letter on one side ("call07700900123") only a phone with a trunk 0 or a + counts.
func (r textRule) standsAlone(text, kind string, start, end int) bool {
	before := start > 0 && isLetter(text[start-1])
	after := end < len(text) && isLetter(text[end])
	if r.Check != "number" || (!before && !after) {
		return true
	}
	return (!before || !after) && kind == "phone" && strings.ContainsRune("0+(", rune(text[start]))
}

func isLetter(c byte) bool { return (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') }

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
	case looksLikeDate(v):
		return "", false
	case IsPhone(v):
		return "phone", true
	case plain && IsCitizenID(v):
		return "citizen_id", true
	case IsPhoneShape(v):
		return "phone", true
	}
	return "", false
}

// IsPhoneShape says whether a number is written as a phone in any country's form: + or 00 with an international
// length, a trunk 0 with a national length, or 10 to 11 digits in 2 to 5 groups. Date shapes are never phones.
func IsPhoneShape(v string) bool {
	ph := rules.Phone
	if looksLikeDate(v) || !balancedBrackets(v) {
		return false
	}
	d := len(keepDigits(v))
	lead := strings.TrimLeft(v, "(")
	switch {
	case strings.HasPrefix(lead, ph.International.Prefix):
		return within(d, ph.International.lengthOf())
	case strings.HasPrefix(lead, ph.DialOut.Prefix):
		return within(d, ph.DialOut.lengthOf())
	case strings.HasPrefix(lead, ph.Trunk.Prefix):
		if keepDigits(v) == v {
			return d >= ph.Trunk.PlainMinDigits && d <= ph.Trunk.PlainMaxDigits
		}
		return within(d, ph.Trunk.lengthOf())
	}
	return groupedPhone(v, d)
}

// looksLikeDate says whether a number holds a date shape or doubled separators, which no phone has.
func looksLikeDate(v string) bool {
	for _, re := range rules.Phone.notPhone {
		if re.MatchString(v) {
			return true
		}
	}
	return false
}

func (l lengthRule) lengthOf() [2]int { return [2]int{l.MinDigits, l.MaxDigits} }

func within(d int, r [2]int) bool { return d >= r[0] && d <= r[1] }

func groupedPhone(v string, d int) bool {
	g := rules.Phone.Grouped
	groups := strings.FieldsFunc(v, func(r rune) bool { return r == ' ' || r == '.' || r == '-' || r == '(' || r == ')' })
	if d < g.MinDigits || d > g.MaxDigits || len(groups) < g.MinGroups || len(groups) > g.MaxGroups || !strings.ContainsRune(g.FirstDigits, rune(groups[0][0])) {
		return false
	}
	for _, x := range groups {
		if len(x) < g.MinGroupDigits || len(x) > g.MaxGroupDigits {
			return false
		}
	}
	return true
}

func balancedBrackets(v string) bool {
	open := strings.Count(v, "(")
	if open != strings.Count(v, ")") || open > 1 {
		return false
	}
	if open == 0 {
		return true
	}
	i, j := strings.Index(v, "("), strings.Index(v, ")")
	inner := v[i+1 : j]
	return i < j && inner != "" && keepDigits(inner) == inner
}
