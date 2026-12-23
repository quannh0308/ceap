package writeup

import (
	"math"
	"regexp"
	"strconv"
	"strings"
)

var (
	rangeLabel = regexp.MustCompile(`\b\d[\d,]*(?:\.\d+)?(?: to |-)\d[\d,]*(?:\.\d+)?\b`)
	wordToken  = regexp.MustCompile(`[A-Za-z][A-Za-z]*(?:-[A-Za-z]+)*`)
	percentVal = regexp.MustCompile(`(\d+(?:\.\d+)?)%`)
	countVal   = regexp.MustCompile(`\b\d{1,3}(?:,\d{3})+\b|\b\d{2,}\b`)
	dateLike   = regexp.MustCompile(`^\d{4}-\d{2}$`)
)

// groupItem is one group a line names: its labels (a range such as 1-12, or a name such as Month-to-month) and the
// values it states for that group, a share at one decimal or a count.
type groupItem struct {
	labels []string
	values []string
}

// groupItems are the groups a line names: each item of a list ("36.7% at tenure 1-12 (245), 7.6% at …") is one
// group, and a line with no list is one group.
func groupItems(text string) []groupItem {
	var pieces []string
	for _, sentence := range strings.Split(text, ". ") {
		for _, p := range strings.Split(sentence, "; ") {
			pieces = append(pieces, strings.Split(p, ", ")...)
		}
	}
	listed := 0
	for _, p := range pieces {
		if percentVal.MatchString(p) {
			listed++
		}
	}
	if listed < 2 {
		pieces = []string{text}
	}
	out := make([]groupItem, 0, len(pieces))
	for _, p := range pieces {
		if g := readGroup(p); len(g.labels) > 0 && len(g.values) > 0 {
			out = append(out, g)
		}
	}
	return out
}

func readGroup(p string) groupItem {
	var g groupItem
	rest := p
	for _, m := range rangeLabel.FindAllStringIndex(p, -1) {
		l := p[m[0]:m[1]]
		if dateLike.MatchString(l) || partOfTime(p, m[0], m[1]) {
			continue
		}
		g.labels = append(g.labels, strings.ReplaceAll(strings.ReplaceAll(l, " to ", "-"), ",", ""))
		rest = strings.Replace(rest, l, " ", 1)
	}
	g.labels = append(g.labels, names(p)...)
	for _, m := range percentVal.FindAllStringSubmatch(rest, -1) {
		if v, err := strconv.ParseFloat(m[1], 64); err == nil {
			g.values = append(g.values, strconv.FormatFloat(math.Round(v*10)/10, 'f', 1, 64)+"%")
		}
		rest = strings.Replace(rest, m[0], " ", 1)
	}
	for _, c := range countVal.FindAllString(rest, -1) {
		g.values = append(g.values, strings.ReplaceAll(c, ",", ""))
	}
	return g
}

// partOfTime says whether a range sits inside a clock time or a date, such as 16:00 to 19:59 or 2008-11-09 to 2008-11-10,
// which name a span and not a group.
func partOfTime(p string, start, end int) bool {
	before := start > 0 && strings.ContainsRune(":-/", rune(p[start-1]))
	after := end < len(p) && strings.ContainsRune(":-/", rune(p[end]))
	return before || after
}

// starters are capitalized words that start a phrase and name no group.
var starters = map[string]bool{"the": true, "this": true, "these": true, "that": true, "they": true, "there": true, "its": true, "and": true, "but": true}

// names are the words of a piece that name a group: a hyphenated word, or a capitalized word that does not start a
// sentence, both read in lower case.
func names(p string) []string {
	var out []string
	for _, m := range wordToken.FindAllStringIndex(p, -1) {
		w := p[m[0]:m[1]]
		before := strings.TrimRight(p[:m[0]], " ")
		starts := before == "" || strings.HasSuffix(before, ".") || strings.HasSuffix(before, ":") || strings.HasSuffix(before, `"`)
		if starters[strings.ToLower(w)] {
			continue
		}
		if strings.Contains(w, "-") || len(w) > 2 && w[0] >= 'A' && w[0] <= 'Z' && !starts {
			out = append(out, strings.ToLower(w))
		}
	}
	return out
}

// sameListGroup is a group two lines both name, with a value they both state for it, or empty: a list item of one
// line and a sentence of another that describe one group describe one finding.
func sameListGroup(a, b *Fact) string {
	for _, x := range groupItems(a.Text) {
		for _, y := range groupItems(b.Text) {
			label, value := shared(x.labels, y.labels), shared(x.values, y.values)
			if label != "" && value != "" {
				return label + ", " + value
			}
		}
	}
	return ""
}

func shared(a, b []string) string {
	for _, x := range a {
		for _, y := range b {
			if x == y {
				return x
			}
		}
	}
	return ""
}
