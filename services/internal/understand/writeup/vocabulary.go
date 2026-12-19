package writeup

import (
	"regexp"
	"slices"
	"strings"
)

var (
	plainWord = regexp.MustCompile(`[\p{L}]+`)
	// linkWords are the only words Bedrock may add that its facts' texts do not hold: it may drop, keep and reorder
	// the words code wrote, and join them with these, so it cannot rename a measure or a value.
	linkWords = wordSet("a an the of in on at by for with and or but to from as per than this these that those it its " +
		"they their there here is are was were be been has have had so also only both each while when where which who " +
		"what then same such not no")
)

func wordSet(words string) map[string]bool {
	out := map[string]bool{}
	for _, w := range strings.Fields(words) {
		out[w] = true
	}
	return out
}

// newWords are Bedrock's own words that are neither link words nor, by their stems, words of the cited facts' texts.
func newWords(words string, cited []*Fact) []string {
	known := map[string]bool{}
	for _, f := range cited {
		for _, w := range plainWord.FindAllString(strings.ToLower(f.Base+" "+f.Text), -1) {
			known[stem(w)] = true
		}
	}
	var out []string
	for _, w := range plainWord.FindAllString(strings.ToLower(words), -1) {
		if !linkWords[w] && !known[stem(w)] {
			out = append(out, w)
		}
	}
	return out
}

// linkWordList lists the words Bedrock may add, for its prompt.
func linkWordList() string {
	keys := make([]string, 0, len(linkWords))
	for w := range linkWords {
		keys = append(keys, w)
	}
	slices.Sort(keys)
	return strings.Join(keys, ", ")
}

func stem(w string) string {
	for _, suffix := range []string{"ies", "es", "s", "ed", "ing"} {
		if len(w) > len(suffix)+3 && strings.HasSuffix(w, suffix) {
			return strings.TrimSuffix(w, suffix)
		}
	}
	return w
}
