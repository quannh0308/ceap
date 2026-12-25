package personal

import (
	_ "embed"
	"encoding/json"
	"regexp"
	"slices"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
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
	International lengthRule  `json:"international"`
	DialOut       dialOutRule `json:"dialOut"`
	Trunk         trunkRule   `json:"trunk"`
	Grouped       groupRule   `json:"grouped"`
	Plain         plainRule   `json:"plain"`
	Cued          lengthRule  `json:"cued"`
	NotPhone      []string    `json:"notPhone"`
	Decimal       string      `json:"decimal"`
	IP            string      `json:"ip"`
	Thousands     string      `json:"thousands"`
	Years         string      `json:"years"`
	IDToken       tokenRule   `json:"idToken"`
	CueWindow     int         `json:"cueWindow"`
	PhoneWords    []string    `json:"phoneWords"`
	IDWords       []string    `json:"idWords"`
	DropGroups    int         `json:"dropGroups"`
	Fraction      string      `json:"fraction"`
	notPhone      []*regexp.Regexp
	decimal, ip   *regexp.Regexp
	thousands     *regexp.Regexp
	years         *regexp.Regexp
	fraction      *regexp.Regexp
}

type lengthRule struct {
	Prefix    string `json:"prefix"`
	MinDigits int    `json:"minDigits"`
	MaxDigits int    `json:"maxDigits"`
}

type dialOutRule struct {
	Prefixes  []string `json:"prefixes"`
	MinDigits int      `json:"minDigits"`
	MaxDigits int      `json:"maxDigits"`
}

// dialOutPrefix says whether a number starts with an international prefix: + or a dial-out code.
func dialOutPrefix(lead string) bool {
	return strings.HasPrefix(lead, rules.Phone.International.Prefix) ||
		slices.ContainsFunc(rules.Phone.DialOut.Prefixes, func(p string) bool { return strings.HasPrefix(lead, p) })
}

type trunkRule struct {
	lengthRule
	PlainMinDigits int `json:"plainMinDigits"`
	PlainMaxDigits int `json:"plainMaxDigits"`
}

type groupRule struct {
	MinDigits          int `json:"minDigits"`
	MaxDigits          int `json:"maxDigits"`
	MinGroups          int `json:"minGroups"`
	MaxGroups          int `json:"maxGroups"`
	MinGroupDigits     int `json:"minGroupDigits"`
	MaxGroupDigits     int `json:"maxGroupDigits"`
	OneDigitLeadDigits int `json:"oneDigitLeadDigits"`
}

type plainRule struct {
	MinDigits        int    `json:"minDigits"`
	MaxDigits        int    `json:"maxDigits"`
	ShortMaxDigits   int    `json:"shortMaxDigits"`
	ShortFirstDigits string `json:"shortFirstDigits"`
}

type tokenRule struct {
	MinLength     int `json:"minLength"`
	MinHexLetters int `json:"minHexLetters"`
	MinSwitches   int `json:"minSwitches"`
}

// Match is one personal value found in a text: its kind and its byte span.
type Match struct {
	Kind  string `json:"kind"`
	Start int    `json:"start"`
	End   int    `json:"end"`
}

// context is what the text around a number says: a phone or ID word just before the number run, whether the number
// sits inside an ID token, and whether it touches letters.
type context struct {
	phoneWord, idWord, idToken, letterBefore, letterAfter bool
}

var (
	rules      = readPatterns()
	cardGroups = regexp.MustCompile(rules.CardGroups)
	lastWord   = regexp.MustCompile(`(\pL+)[^\pL\p{Nd}_]{0,3}$`)
	groupSplit = regexp.MustCompile(`[ ./()\-]`)
)

func readPatterns() patterns {
	var p patterns
	if err := json.Unmarshal(patternsFile, &p); err != nil {
		panic("personal patterns.json: " + err.Error())
	}
	for i := range p.Text {
		p.Text[i].re = regexp.MustCompile(p.Text[i].Find)
	}
	ph := &p.Phone
	for _, n := range ph.NotPhone {
		ph.notPhone = append(ph.notPhone, regexp.MustCompile(n))
	}
	ph.decimal, ph.ip = regexp.MustCompile(ph.Decimal), regexp.MustCompile(ph.IP)
	ph.thousands, ph.years = regexp.MustCompile(ph.Thousands), regexp.MustCompile(ph.Years)
	ph.fraction = regexp.MustCompile(ph.Fraction)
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

// findAll lists the kept values of one rule. The search resumes right after a found value, on the rest of the text,
// so a value next to another is still found.
func (r textRule) findAll(text string) []Match {
	var out []Match
	for pos := 0; pos < len(text); {
		idx := r.re.FindStringSubmatchIndex(text[pos:])
		if idx == nil {
			break
		}
		next := pos + idx[1]
		if idx[2*r.Group] >= 0 {
			s, e := pos+idx[2*r.Group], pos+idx[2*r.Group+1]
			next = max(e, pos+idx[0]+1)
			if kind, ks, ke, ok := r.keepPart(text, s, e); ok {
				out = append(out, Match{Kind: kind, Start: ks, End: ke})
				next = ke
			}
		}
		pos = next
	}
	return out
}

// keepPart tries the whole candidate, then for numbers the candidate less up to dropGroups groups (split at spaces and
// slashes) at its back or front, or less a trailing 1-2 digit fraction; such a part counts only as a phone. A run in
// card shape is never cut into parts.
func (r textRule) keepPart(text string, s, e int) (kind string, start, end int, ok bool) {
	v := text[s:e]
	if r.Check != "number" {
		kind, ok := r.keep(v)
		return kind, s, e, ok
	}
	ts, te := trimBrackets(v)
	v, s = v[ts:te], s+ts
	international := dialOutPrefix(strings.TrimLeft(v, "("))
	for i, p := range candidateParts(v, rules.Phone.DropGroups) {
		if i > 0 && cardGroups.MatchString(v) {
			break
		}
		if i > 0 && international {
			continue
		}
		ctx := readContext(text, s+p[0], s+p[1], s)
		part := v[p[0]:p[1]]
		if i > 0 && isPhoneShape(part, ctx) {
			return "phone", s + p[0], s + p[1], true
		}
		if kind, ok := keepNumber(part, ctx); ok && i == 0 {
			return kind, s + p[0], s + p[1], true
		}
	}
	return "", 0, 0, false
}

// trimBrackets trims what belongs to the text around a number run: a bracket pair around the whole run, and an
// unmatched bracket at either end, so "((21) 3456-7890)" and "(tel. (030) 1234 5678)" are judged on the number alone.
func trimBrackets(v string) (start, end int) {
	i, j := 0, len(v)
	for i < j {
		w := v[i:j]
		opens, closes := strings.Count(w, "("), strings.Count(w, ")")
		switch {
		case w[0] == '(' && w[len(w)-1] == ')' && matchingClose(w) == len(w)-1:
			i, j = i+1, j-1
		case w[0] == '(' && opens > closes:
			i++
		case w[len(w)-1] == ')' && closes > opens:
			j--
		default:
			return i, j
		}
	}
	return i, j
}

// matchingClose is the index of the bracket that closes the one at w[0], or -1.
func matchingClose(w string) int {
	depth := 0
	for k := 0; k < len(w); k++ {
		switch w[k] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return k
			}
		}
	}
	return -1
}

func candidateParts(v string, n int) [][2]int {
	spaces := []int{}
	for i := 0; i < len(v); i++ {
		if v[i] == ' ' || v[i] == '/' {
			spaces = append(spaces, i)
		}
	}
	parts := [][2]int{{0, len(v)}}
	for k := 1; k <= n && k <= len(spaces); k++ {
		parts = append(parts, [2]int{0, spaces[len(spaces)-k]}, [2]int{spaces[k-1] + 1, len(v)})
	}
	if loc := rules.Phone.fraction.FindStringIndex(v); loc != nil {
		parts = append(parts, [2]int{0, loc[0]})
	}
	return parts
}

func (r textRule) keep(v string) (string, bool) {
	if r.Check == "iban" {
		return r.Kind, IsIBAN(v)
	}
	return r.Kind, true
}

// readContext reads the cue words before the whole number run (cueAt), so a part of the run keeps the run's cue.
func readContext(text string, start, end, cueAt int) context {
	ph := rules.Phone
	before := strings.ToLower(lastRunes(text[:cueAt], ph.CueWindow))
	ctx := context{phoneWord: slices.ContainsFunc(ph.PhoneWords, func(w string) bool { return hasWord(before, w) })}
	if m := lastWord.FindStringSubmatch(before); m != nil && !ctx.phoneWord {
		ctx.idWord = slices.Contains(ph.IDWords, m[1])
	}
	if !ctx.phoneWord && strings.HasSuffix(strings.TrimRight(before, " "), "#") {
		ctx.idWord = true
	}
	ctx.idToken = isIDToken(tokenAround(text, start, end))
	if r, _ := utf8.DecodeLastRuneInString(text[:start]); start > 0 && unicode.IsLetter(r) {
		ctx.letterBefore = true
	}
	if r, _ := utf8.DecodeRuneInString(text[end:]); end < len(text) && unicode.IsLetter(r) {
		ctx.letterAfter = true
	}
	return ctx
}

func lastRunes(s string, n int) string {
	i := len(s)
	for k := 0; k < n && i > 0; k++ {
		_, size := utf8.DecodeLastRuneInString(s[:i])
		i -= size
	}
	return s[i:]
}

func hasWord(text, word string) bool {
	for i := strings.Index(text, word); i >= 0; {
		j := i + len(word)
		if (i == 0 || !isASCIILower(text[i-1])) && (j == len(text) || !isASCIILower(text[j])) {
			return true
		}
		k := strings.Index(text[i+1:], word)
		if k < 0 {
			break
		}
		i += 1 + k
	}
	return false
}

func isASCIILower(c byte) bool { return c >= 'a' && c <= 'z' }

func tokenAround(text string, start, end int) string {
	i, j := start, end
	for i > 0 {
		r, size := utf8.DecodeLastRuneInString(text[:i])
		if !isAlnum(r) && r != '-' {
			break
		}
		i -= size
	}
	for j < len(text) {
		r, size := utf8.DecodeRuneInString(text[j:])
		if !isAlnum(r) && r != '-' {
			break
		}
		j += size
	}
	return text[i:j]
}

func isAlnum(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }

// isIDToken says whether a token is a hex hash or UUID, or switches between letters and digits 3 or more times.
func isIDToken(token string) bool {
	t := rules.Phone.IDToken
	hexLetters, allHex := 0, true
	var kinds []bool
	for _, r := range token {
		if strings.ContainsRune("abcdefABCDEF", r) {
			hexLetters++
		}
		if !strings.ContainsRune("0123456789abcdefABCDEF-", r) {
			allHex = false
		}
		if isAlnum(r) {
			kinds = append(kinds, unicode.IsDigit(r))
		}
	}
	if utf8.RuneCountInString(token) >= t.MinLength && hexLetters >= t.MinHexLetters && allHex {
		return true
	}
	switches := 0
	for i := 1; i < len(kinds); i++ {
		if kinds[i] != kinds[i-1] {
			switches++
		}
	}
	return switches >= t.MinSwitches
}

func overlapsAny(all []Match, m Match) bool {
	for _, a := range all {
		if m.Start < a.End && a.Start < m.End {
			return true
		}
	}
	return false
}

func keepNumber(v string, ctx context) (string, bool) {
	plain := keepDigits(v) == v
	touching := ctx.letterBefore || ctx.letterAfter
	switch {
	case ctx.idToken:
		return "", false
	case !touching && cardGroups.MatchString(v) && IsCard(v):
		return "card_number", true
	case !touching && plain && IsCard(v) && len(v) >= minPlainCardDigits:
		return "card_number", true
	case neverPhone(v):
		return "", false
	case !touching && plain && IsCitizenID(v):
		return "citizen_id", true
	case isPhoneShape(v, ctx):
		return "phone", true
	}
	return "", false
}

// plusLed says whether a number starts with + or a dial-out code followed by a separator, which no ID does, so an ID
// word before it does not rule it out.
func plusLed(v string) bool {
	lead := strings.TrimLeft(v, "(")
	return strings.HasPrefix(lead, "+") || (dialOutPrefix(lead) && keepDigits(v) != v)
}

// minPlainCardDigits is the shortest plain number that counts as a card, so a 13 or 14 digit EAN or GTIN code with a
// passing check digit is not a card; a card written in groups may be shorter.
const minPlainCardDigits = 15

// IsPhoneShape says whether a number standing alone is written as a phone in any country's form; see patterns.json.
func IsPhoneShape(v string) bool { return isPhoneShape(v, context{}) }

func isPhoneShape(v string, ctx context) bool {
	ph := rules.Phone
	if refusedByContext(v, ctx) {
		return false
	}
	d := len(keepDigits(v))
	lead := strings.TrimLeft(v, "(")
	plain := keepDigits(v) == v
	switch {
	case strings.HasPrefix(lead, ph.International.Prefix):
		return within(d, ph.International)
	case dialOutPrefix(lead) && !plain:
		return d >= ph.DialOut.MinDigits && d <= ph.DialOut.MaxDigits
	case ctx.phoneWord:
		return within(d, ph.Cued)
	case ph.thousands.MatchString(v):
		return false
	case dialOutPrefix(lead):
		return !plain && d >= ph.DialOut.MinDigits && d <= ph.DialOut.MaxDigits
	case strings.HasPrefix(lead, ph.Trunk.Prefix):
		if plain {
			return d >= ph.Trunk.PlainMinDigits && d <= ph.Trunk.PlainMaxDigits
		}
		return within(d, ph.Trunk.lengthRule)
	case plain:
		return plainPhone(v, d)
	}
	return groupedPhone(v, d)
}

// refusedByContext says whether an ID word or token, a never-phone shape, or letters around a number rule it out.
func refusedByContext(v string, ctx context) bool {
	if (ctx.idWord && !plusLed(v)) || ctx.idToken || neverPhone(v) || !balancedBrackets(v) {
		return true
	}
	if ctx.letterBefore && ctx.letterAfter && !ctx.phoneWord {
		return true
	}
	plain := keepDigits(v) == v
	touching := ctx.letterBefore || ctx.letterAfter
	return plain && touching && !ctx.phoneWord && !strings.HasPrefix(strings.TrimLeft(v, "("), "0")
}

func within(d int, l lengthRule) bool { return d >= l.MinDigits && d <= l.MaxDigits }

func plainPhone(v string, d int) bool {
	p := rules.Phone.Plain
	if d < p.MinDigits || d > p.MaxDigits {
		return false
	}
	return d > p.ShortMaxDigits || strings.ContainsRune(p.ShortFirstDigits, rune(v[0]))
}

func groupedPhone(v string, d int) bool {
	g := rules.Phone.Grouped
	var groups []string
	for _, x := range groupSplit.Split(v, -1) {
		if x != "" {
			groups = append(groups, x)
		}
	}
	if d < g.MinDigits || d > g.MaxDigits || len(groups) < g.MinGroups || len(groups) > g.MaxGroups {
		return false
	}
	if len(groups[0]) == 1 && d != g.OneDigitLeadDigits {
		return false
	}
	for _, x := range groups {
		if len(x) < g.MinGroupDigits || len(x) > g.MaxGroupDigits {
			return false
		}
	}
	return true
}

// looksLikeDate says whether a number holds a date with a 4-digit year or doubled separators, which no phone has.
func looksLikeDate(v string) bool {
	for _, re := range rules.Phone.notPhone {
		if re.MatchString(v) {
			return true
		}
	}
	return false
}

// neverPhone says whether a number is a date, a decimal, an IP address or a year list.
func neverPhone(v string) bool {
	ph := rules.Phone
	return looksLikeDate(v) || ph.decimal.MatchString(v) || ph.ip.MatchString(v) || ph.years.MatchString(v)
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
	if i > j {
		return false
	}
	inner := strings.TrimLeft(v[i+1:j], "+")
	return inner != "" && keepDigits(inner) == inner
}
