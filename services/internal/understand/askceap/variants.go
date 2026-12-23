package askceap

import (
	"fmt"
	"log/slog"
	"strings"
	"unicode"
)

// spelled folds a word's spelling variants together: case is folded and a run of one letter is one letter, so
// "cancelled" and "canceled", or "travelled" and "traveled", read the same.
func spelled(s string) string {
	var b strings.Builder
	var last rune
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) && r == last {
			continue
		}
		b.WriteRune(r)
		last = r
	}
	return b.String()
}

// spelledValue is the one known value a text matches by its spelling variant, as canceled for "cancelled".
func spelledValue(values []string, s string) (string, bool) {
	want, found := spelled(s), ""
	for _, v := range values {
		if spelled(v) != want {
			continue
		}
		if found != "" && found != v {
			return "", false
		}
		found = v
	}
	return found, found != ""
}

// spellingNotes say which filter value CEAP read in a spelling the question does not use: "cancelled" in the
// question is order status canceled in the data.
func (c *Checked) spellingNotes(text string) []string {
	low := strings.ToLower(text)
	var out []string
	for _, f := range c.Plan.Filters {
		for _, v := range filterValues(f) {
			if len(v) < minNamedValue || containsWord(low, strings.ToLower(v)) {
				continue
			}
			for _, w := range valueWord.FindAllString(low, -1) {
				if spelled(w) == spelled(v) || spelled(singular(w)) == spelled(v) {
					slog.Info("plan check: spelling variant", "asked", w, "value", v, "column", f.Column)
					out = append(out, fmt.Sprintf("CEAP read %q as %s %s, its spelling in the data.", w, c.columnWords(f.Column), v))
					break
				}
			}
		}
	}
	return out
}
