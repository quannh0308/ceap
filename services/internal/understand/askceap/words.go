package askceap

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
)

// ErrUngrounded is a text that names something the plan does not: a value of a column, or a proper word such as a
// place, that neither the read-as line, nor a number phrase, nor a group of the result holds.
var ErrUngrounded = errors.New("the text names what the plan does not")

// plainWords may start a sentence or stand capitalised in an answer without naming anything the plan must hold.
var plainWords = []string{
	"a", "an", "the", "there", "this", "that", "these", "those", "it", "its", "in", "on", "at", "of", "for", "by", "from",
	"to", "with", "and", "or", "but", "so", "as", "all", "each", "every", "both", "overall", "total", "altogether", "across",
	"between", "during", "over", "under", "about", "around", "out", "among", "when", "where", "while", "after", "before",
	"compared", "than", "more", "fewer", "less", "most", "least", "other", "only", "no", "not", "none", "one", "two",
	"some", "were", "was", "is", "are", "had", "has", "have", "saw", "made", "came", "ceap", "data", "answer", "yes",
	"share", "rate", "count", "number", "mean", "average", "sum", "per", "rows", "row", "group", "groups", "despite",
	"together", "meanwhile", "however", "also", "still", "yet", "then", "thus", "here", "either", "neither", "longer",
	"shorter", "higher", "lower", "larger", "smaller", "combined", "nearly", "roughly", "almost", "just", "whereas",
	"meaning", "representing", "which", "what", "who", "how", "year", "years", "month", "months", "day", "days",
}

var capitalWord = regexp.MustCompile(`\b\p{Lu}[\pL'-]*`)

// internalWord is a word of CEAP's plans, not of the data: an answer says fraud or churn, never outcome, and a count,
// never filled.
var internalWord = regexp.MustCompile(`(?i)\b(outcomes?|filled)\b`)

var lastWord = regexp.MustCompile(`\pL{3,}$`)

// trailingNote is what a count phrase may hold after its noun: "29,754 rides after the clean rules (1,702 left out)".
var trailingNote = regexp.MustCompile(`(\s+after the clean rules)?\s*\([^)]*\)$`)

// checkRepeatedNoun refuses a text that says a phrase's noun again right after it, as in "131,131,805 rides taxi
// rides": the phrase already holds its noun.
func checkRepeatedNoun(text string, phrases Phrases) error {
	for _, p := range phrases {
		w := lastWord.FindString(p)
		if w == "" {
			continue
		}
		again := regexp.MustCompile(`(?i)^\s+(?:[\pL'-]+\s+){0,2}?` + regexp.QuoteMeta(w) + `\b`)
		for rest := text; ; {
			i := strings.Index(rest, p)
			if i < 0 {
				break
			}
			rest = rest[i+len(p):]
			if again.MatchString(rest) {
				return fmt.Errorf("%w: the noun %q is said twice", ErrUngrounded, w)
			}
		}
	}
	return nil
}

var timeWordBefore = regexp.MustCompile(`(?i)\b(during|since|until|on)\s+$`)

// checkTimeBeforeNumber refuses a text that puts a measure's number where a time belongs, as in "the total tip amount
// in taxi rides during 19,421,166 USD": the sentence lost the month it meant to name.
func (c *Checked) checkTimeBeforeNumber(text string, phrases Phrases) error {
	for name, p := range phrases {
		if _, ok := c.measureOf(name); !ok {
			continue
		}
		for i := strings.Index(text, p); i >= 0; {
			if timeWordBefore.MatchString(text[:i]) {
				return fmt.Errorf("%w: a time word stands before the number %q", ErrUngrounded, p)
			}
			j := strings.Index(text[i+len(p):], p)
			if j < 0 {
				break
			}
			i += len(p) + j
		}
	}
	return nil
}

// checkNounAfter refuses a text that puts the table's row noun right after a phrase that holds its own noun, as in
// "796 error lines networks".
func (c *Checked) checkNounAfter(text string, phrases Phrases) error {
	noun := strings.ToLower(strings.TrimSpace(c.Table.Noun))
	if noun == "" || noun == "row" || noun == "rows" {
		return nil
	}
	after := regexp.MustCompile(`(?i)^\s+` + regexp.QuoteMeta(strings.TrimSuffix(noun, "s")) + `s?\b`)
	for name, p := range phrases {
		if m, ok := c.measureOf(name); !ok || !c.countLike(m) || strings.HasPrefix(name, "share_") || lastWord.FindString(trailingNote.ReplaceAllString(p, "")) == "" {
			continue
		}
		if err := c.checkAfterPhrase(text, name, p, noun, after); err != nil {
			return err
		}
	}
	return nil
}

func (c *Checked) checkAfterPhrase(text, name, p, noun string, after *regexp.Regexp) error {
	for rest := text; ; {
		i := strings.Index(rest, p)
		if i < 0 {
			return nil
		}
		rest = rest[i+len(p):]
		if after.MatchString(rest) {
			return fmt.Errorf("%w: the noun %q follows %q", ErrUngrounded, noun, p)
		}
		if w := c.countedAgain(name, rest); w != "" {
			return fmt.Errorf("%w: %q follows %q, which already says what it counts", ErrUngrounded, w, p)
		}
	}
}

var countedAgainWords = regexp.MustCompile(`(?i)^\s+((?:distinct|unique|different)\s+[\pL]+)`)

// countedAgain is the words a text puts right after a count's phrase that count it again: "distinct descriptions" after
// "2,406 products (counted by description)", or the counted column's own noun.
func (c *Checked) countedAgain(name, rest string) string {
	if m := countedAgainWords.FindStringSubmatch(rest); m != nil {
		return m[1]
	}
	m, _ := c.measureOf(name)
	kind, args := measureKind(m.Measure)
	if _, _, cut := timeCut(first(args, "")); kind != KindDistinct || cut {
		return ""
	}
	by := strings.TrimSuffix(c.Table.columnNoun(args[0]), "s")
	if loc := regexp.MustCompile(`(?i)^\s+(` + regexp.QuoteMeta(by) + `s?)\b`).FindStringSubmatch(rest); loc != nil {
		return loc[1]
	}
	return ""
}

// CheckWords refuses an answer text that names a value or a proper word the plan does not hold. The model writes the
// words around the numbers; a place or a value it adds on its own, such as Manhattan for a count over all boroughs,
// would make a right number answer another question. Vocabulary: the read-as line, the number phrases, the result
// groups' keys and the notes; anything else that is a known value of a column, or that is capitalised and not a
// plain word, is refused.
func CheckWords(text, readAs string, phrases Phrases, groups []Group, notes []string, s *Scope) error {
	if HasPlaceholder(text) {
		return fmt.Errorf("%w: a placeholder is left: %q", ErrUngrounded, placeholder.FindString(text))
	}
	if err := checkRepeatedNoun(text, phrases); err != nil {
		return err
	}
	if err := checkGroupKeys(text, groups); err != nil {
		return err
	}
	prose := withoutPhrases(text, phrases)
	if w := internalWord.FindString(prose); w != "" {
		return fmt.Errorf("%w: the internal word %q", ErrUngrounded, w)
	}
	known := vocabulary(readAs, phrases, groups, notes)
	if err := checkCapitals(prose, wordSet(known)); err != nil {
		return err
	}
	if s == nil {
		return nil
	}
	return checkValues(prose, known, s)
}

// leadGroups is how many of the first groups an answer must name: "which country has the most invoices" names the
// country it found.
const leadGroups = 1

var letter = regexp.MustCompile(`\pL`)

// checkGroupKeys refuses a text that leaves out a word key of its first group, such as United Kingdom.
func checkGroupKeys(text string, groups []Group) error {
	low := strings.ToLower(text)
	for i, g := range groups {
		if i >= leadGroups {
			break
		}
		for _, k := range g.Keys {
			if letter.MatchString(k) && !strings.Contains(low, strings.ToLower(k)) {
				return fmt.Errorf("%w: the group %q is not named", ErrUngrounded, k)
			}
		}
	}
	return nil
}

// checkLeadNumbers refuses the text of a top-one answer that leaves out a number of its group: "The United Kingdom accounted for
// 91.6%" must also say how many invoices that is, by the count or the share that holds it.
func (c *Checked) checkLeadNumbers(text string, phrases Phrases, groups []Group) error {
	if len(c.Plan.Groups) == 0 || len(groups) == 0 || c.Plan.Limit != 1 {
		return nil
	}
	for _, m := range c.Plan.Measures {
		name := numberName(m.Name, groups[0].Keys)
		p, ok := phrases[name]
		if !ok || strings.Contains(text, p) {
			continue
		}
		if share, ok := phrases["share_"+name]; ok && strings.Contains(share, "(") && strings.Contains(text, share) {
			continue
		}
		return fmt.Errorf("%w: the number %q of the first group is not named", ErrUngrounded, p)
	}
	return nil
}

// HasPlaceholder says whether a text still holds a {name} that no number filled.
func HasPlaceholder(text string) bool { return leftover.MatchString(text) }

var leftover = regexp.MustCompile(`\{[^{}\s]*\}`)

// withoutPhrases blanks every number phrase code wrote, longest first, so only the model's own words are checked.
func withoutPhrases(text string, phrases Phrases) string {
	all := make([]string, 0, len(phrases))
	for _, p := range phrases {
		if p != "" {
			all = append(all, p)
		}
	}
	slices.SortFunc(all, func(a, b string) int { return len(b) - len(a) })
	for _, p := range all {
		text = strings.ReplaceAll(text, p, " ")
	}
	return text
}

func vocabulary(readAs string, phrases Phrases, groups []Group, notes []string) string {
	parts := []string{readAs}
	for _, p := range phrases {
		parts = append(parts, p)
	}
	for _, g := range groups {
		parts = append(parts, g.Keys...)
	}
	return strings.Join(append(parts, notes...), " ")
}

func checkCapitals(prose string, held map[string]bool) error {
	for _, w := range capitalWord.FindAllString(prose, -1) {
		lw := strings.ToLower(strings.Trim(w, "'-"))
		if !held[singular(lw)] && !slices.Contains(plainWords, lw) {
			return fmt.Errorf("%w: %q", ErrUngrounded, w)
		}
	}
	return nil
}

func checkValues(prose, known string, s *Scope) error {
	for _, values := range scopeValueColumns(s) {
		for _, v := range values {
			if len(v) >= minNamedValue && !slices.Contains(plainWords, strings.ToLower(v)) && containsWord(prose, v) && !containsWord(known, v) {
				return fmt.Errorf("%w: %q", ErrUngrounded, v)
			}
		}
	}
	return nil
}

// scopeValueColumns are the known values of every column and lookup column the family may read.
func scopeValueColumns(s *Scope) [][]string {
	var out [][]string
	for i := range s.Tables {
		for _, col := range s.Tables[i].Columns {
			if len(col.Values) > 0 && !col.Hidden {
				out = append(out, col.Values)
			}
		}
	}
	for i := range s.Lookups {
		for _, col := range s.Lookups[i].Columns {
			if len(col.Values) > 0 {
				out = append(out, col.Values)
			}
		}
	}
	return out
}

// groundedText is the answer's text when it names only what its plan holds, else the text code writes from the
// plan and the result groups. Stored answers go through it too, so a wrong text kept before this check is never
// served again.
func groundedText(ans *Answer, c *Checked, s *Scope) (string, bool) {
	if CheckWords(ans.Text, ans.ReadAs, ans.Phrases, ans.Rows, c.Notes, s) == nil {
		return ans.Text, true
	}
	return FillCode(DefaultText(c, &Result{Groups: ans.Rows, Total: totalOf(ans.Numbers, c)}), ans.Phrases), false
}

// totalOf rebuilds the total row of a stored answer from its total_ numbers.
func totalOf(n Numbers, c *Checked) *Group {
	var g *Group
	for _, m := range c.Plan.Measures {
		if v, ok := n["total_"+m.Name]; ok {
			if g == nil {
				g = &Group{Values: map[string]float64{}}
			}
			g.Values[m.Name] = v
		}
	}
	return g
}

var parenWord = regexp.MustCompile(`\(([^()]+)\)`)

// subjectNames are, for each filter of a plan with no groups, the words an answer must hold one of to say what it
// counted: a time filter's phrase, such as May 2012, or a text value, such as Two year, TRANSFER or card.
func (c *Checked) subjectNames(phrases Phrases) [][]string {
	if len(c.Plan.Groups) > 0 {
		return nil
	}
	var out [][]string
	for _, f := range c.Plan.Filters {
		if c.isTimeFilter(f) {
			if name, ok := c.timePhraseName(f, phrases); ok {
				out = append(out, []string{phrases[name]})
			}
			continue
		}
		if f.Op != "=" && f.Op != "in" || f.Column == c.shareColumn() || c.Grain.Name == GrainByValue && f.Column == "kind" {
			continue
		}
		out = append(out, c.valueNames(f)...)
	}
	return out
}

// valueNames are, for each text value of a filter, the value and the words its code names: 1 (card) is card.
func (c *Checked) valueNames(f Filter) [][]string {
	var out [][]string
	for _, v := range filterValues(f) {
		if !letter.MatchString(v) || trueValue(v) || strings.EqualFold(v, "false") {
			continue
		}
		names := []string{v}
		for _, m := range parenWord.FindAllStringSubmatch(columnCodeName(c.realColumn(f), v)+" "+codeName(v), -1) {
			names = append(names, m[1])
		}
		out = append(out, names)
	}
	return out
}

// checkSubject refuses a text with no groups that leaves out what it counted, as in "There were 6,595,770 rides." for
// the card rides of May 2012.
func (c *Checked) checkSubject(text string, phrases Phrases) error {
	for _, names := range c.subjectNames(phrases) {
		if !slices.ContainsFunc(names, func(n string) bool { return containsWord(text, n) }) {
			return fmt.Errorf("%w: the text leaves out %q", ErrUngrounded, names[0])
		}
	}
	return nil
}

func (c *Checked) isTimeFilter(f Filter) bool {
	if c.Table.Cube {
		return slices.Contains(cubeTimeKeys, f.Column) || f.Column == GroupYear
	}
	_, column, cut := timeCut(f.Column)
	if !cut {
		column = f.Column
	}
	col, ok := c.Table.Column(column)
	return ok && col.Time
}

// timePhraseName is the number a time filter's value is named by, such as month_2012_05.
func (c *Checked) timePhraseName(f Filter, phrases Phrases) (string, bool) {
	prefix := slug(f.Column) + "_"
	for _, name := range slices.Sorted(maps.Keys(phrases)) {
		if _, measure := c.measureOf(name); strings.HasPrefix(name, prefix) && !measure {
			return name, true
		}
	}
	return "", false
}

var thereWere = regexp.MustCompile(`(?i)\bthere\s+(?:were|was|are|is)\s+$`)

// checkThereWere refuses "There were" before a number that counts nothing, as in "There were 74.44 months in mean
// monthly charges": a mean or a total is no count of things.
func (c *Checked) checkThereWere(text string, phrases Phrases) error {
	for name, p := range phrases {
		m, ok := c.measureOf(name)
		if !ok || c.countLike(m) || strings.HasPrefix(name, "share_") {
			continue
		}
		if i := strings.Index(text, p); i >= 0 && thereWere.MatchString(text[:i]) {
			return fmt.Errorf("%w: there were before %q", ErrUngrounded, p)
		}
	}
	return nil
}

// subjectText is what a text with no groups says it counted, with each time as its placeholder: "where contract is
// Two year", or "where payment type is 1 (card), in {month_2012_05}".
func (c *Checked) subjectText(phrases Phrases) string {
	if len(c.Plan.Groups) > 0 {
		return ""
	}
	var where, times []string
	for _, f := range c.Plan.Filters {
		switch {
		case c.isTimeFilter(f):
			if name, ok := c.timePhraseName(f, phrases); ok {
				times = append(times, "{"+name+"}")
			} else {
				where = append(where, c.filterWords(f))
			}
		case f.Column == c.shareColumn() || c.Grain.Name == GrainByValue && f.Column == "kind":
		case c.Grain.Name == GrainByValue && f.Column == "band":
			where = append(where, words(c.realColumn(f))+" is "+columnCodeName(c.realColumn(f), valueText(f.Value)))
		default:
			where = append(where, c.filterWords(f))
		}
	}
	out := ""
	if len(where) > 0 {
		out = " where " + strings.Join(where, " and ")
	}
	if len(times) > 0 {
		if out != "" {
			out += ","
		}
		out += " in " + strings.Join(times, " and ")
	}
	return out
}

// sentences splits a text after each full stop that ends a sentence.
func sentences(text string) []string {
	var out []string
	for _, s := range strings.SplitAfter(text, ". ") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// dropRepeatedCount takes out a sentence that says a group's count again after a share that holds it: "There were
// 49,103 invoices in the United Kingdom." after "91.6% (49,103 of 53,623 invoices)".
func dropRepeatedCount(out string, phrases Phrases) string {
	for name, share := range phrases {
		count, ok := phrases[strings.TrimPrefix(name, "share_")]
		if !strings.HasPrefix(name, "share_") || !ok || count == "" || !strings.Contains(out, share) || !strings.Contains(share, "("+strings.Fields(count)[0]+" of ") {
			continue
		}
		var kept []string
		for _, s := range sentences(out) {
			if !strings.Contains(s, count) || strings.Contains(s, share) {
				kept = append(kept, s)
			}
		}
		out = strings.Join(kept, " ")
	}
	return out
}
