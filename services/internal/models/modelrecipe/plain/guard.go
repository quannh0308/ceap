package plain

import (
	_ "embed"
	"regexp"
	"slices"
	"strings"
	"sync"
	"unicode"
)

// catalogueGo and cataloguePy are every sentence fragment CEAP's Go and Python code can write, one template per line
// with {} for a slot, read from the code's own string literals, constants and format strings: a Go test
// (TestTheSentenceCatalogueIsCurrent) writes the Go half and scripts/sentence_catalogue.py the Python half.
var (
	//go:embed catalogue_go.txt
	catalogueGo string
	//go:embed catalogue_py.txt
	cataloguePy string
)

// Unmatched, when set, hears every line the guard turned into CEAP's generic sentence, before it is replaced.
var Unmatched func(words string)

var (
	separators    = regexp.MustCompile(`: |; |\. |, `)
	idToken       = regexp.MustCompile(`^(?:\S*[0-9_./:#@=-]\S*|'[^']{1,80}'|"[^"]{1,80}")$`)
	catalogueWord = regexp.MustCompile(`[A-Za-z]+`)
	guardOnce     sync.Once
	byWord        map[string][]*regexp.Regexp
	vocabulary    map[string]bool
)

// maxSlotTokens is how many bounded tokens one slot holds: a name such as "the app's install role rc6-fit".
const maxSlotTokens = 6

func loadCatalogue() {
	byWord, vocabulary = map[string][]*regexp.Regexp{}, map[string]bool{}
	for _, t := range strings.Split(strings.TrimSpace(catalogueGo+"\n"+cataloguePy), "\n") {
		parts := strings.Split(t, "{}")
		for i, p := range parts {
			parts[i] = regexp.QuoteMeta(p)
		}
		re := regexp.MustCompile(`^` + strings.Join(parts, `(.*?)`) + `$`)
		byWord[firstWord(t)] = append(byWord[firstWord(t)], re)
		for _, w := range catalogueWord.FindAllString(strings.ReplaceAll(t, "{}", " "), -1) {
			vocabulary[strings.ToLower(w)] = true
		}
	}
}

func firstWord(t string) string {
	if strings.HasPrefix(t, "{}") {
		return ""
	}
	f := strings.Fields(t)
	if len(f) == 0 {
		return ""
	}
	return f[0]
}

// bounded is whether a slot's value is a few tokens CEAP may put in a sentence: numbers, ids and names (anything
// with a digit, underscore, dot, slash, colon, hash, at, equals or hyphen), a short quoted value, or CEAP's own words.
func bounded(value string) bool {
	tokens := strings.Fields(value)
	if len(tokens) == 0 {
		return value == ""
	}
	if len(tokens) > maxSlotTokens {
		return false
	}
	for _, tok := range tokens {
		bare := strings.TrimRight(tok, ".,;:)")
		if !idToken.MatchString(bare) && !ownWord(bare) {
			return false
		}
	}
	return true
}

// ownWord is a token made only of CEAP's own words, such as "app's".
func ownWord(tok string) bool {
	parts := catalogueWord.FindAllString(tok, -1)
	for _, p := range parts {
		if !vocabulary[strings.ToLower(p)] {
			return false
		}
	}
	return len(parts) > 0
}

func fold(part string) string {
	r := []rune(part)
	if len(r) > 1 && unicode.IsUpper(r[0]) && unicode.IsLower(r[1]) {
		r[0] = unicode.ToLower(r[0])
	}
	return string(r)
}

// shortFragment is how many bounded tokens a fragment may hold with no template: a step or block name ("trial").
const shortFragment = 2

func knownFragment(part string) bool {
	if len(strings.Fields(part)) <= shortFragment && bounded(part) {
		return true
	}
	for _, re := range slices.Concat(byWord[firstWord(part)], byWord[""]) {
		m := re.FindStringSubmatch(part)
		if m == nil {
			continue
		}
		ok := true
		for _, v := range m[1:] {
			ok = ok && bounded(v)
		}
		if ok {
			return true
		}
	}
	return false
}

// Known is whether every fragment of owner words is a sentence fragment of CEAP's catalogue, its slots holding only
// bounded tokens. CEAP's marks are read first.
func Known(words string) bool {
	guardOnce.Do(loadCatalogue)
	w, _ := Owned(words)
	if w == "" {
		w = strings.TrimSpace(words)
	}
	for _, part := range separators.Split(w, -1) {
		part = strings.TrimSpace(strings.TrimRight(strings.TrimSpace(part), "."))
		if part != "" && !knownFragment(fold(part)) {
			return false
		}
	}
	return true
}

// Guard is owner words as they may be stored or shown: the words when every fragment is in CEAP's catalogue, else
// CEAP's generic sentence for the step, with CEAP's mark kept. replaced says the original must go to the log.
func Guard(words, step string) (guarded string, replaced bool) {
	if strings.TrimSpace(words) == "" || Known(words) {
		return words, false
	}
	if Unmatched != nil {
		Unmatched(words)
	}
	return markOf(words) + UnexpectedWords(step), true
}
