package business

import (
	"regexp"
	"slices"
	"strings"
)

var (
	wordPattern       = regexp.MustCompile(`[a-z]+`)
	identifierPattern = regexp.MustCompile(`[A-Za-z_]+[A-Za-z0-9_]*\d[A-Za-z0-9_]*|\d+[A-Za-z_][A-Za-z0-9_]*`)
	genericWords      = map[string]bool{"id": true, "at": true, "date": true, "time": true, "name": true, "code": true, "value": true,
		"type": true, "no": true, "number": true, "count": true, "total": true, "is": true, "of": true, "key": true}
	roleSynonyms = [][]string{
		{"price", "amount", "cost", "spend", "money", "paid", "payment"},
		{"customer", "person", "buyer", "user", "client", "people"},
		{"product", "item", "stock", "sku", "article"},
		{"review", "rating", "score", "star"},
		{"order", "purchase", "invoice"},
	}
)

func stem(w string) string {
	if len(w) > 3 && strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") {
		return w[:len(w)-1]
	}
	return w
}

func textWords(s string) []string {
	var out []string
	for _, w := range wordPattern.FindAllString(strings.ToLower(s), -1) {
		out = append(out, stem(w))
	}
	return out
}

func columnWords(g Group) map[string]bool {
	out := map[string]bool{}
	for _, t := range g.Tables {
		for ic := range t.Columns {
			for _, w := range textWords(t.Columns[ic].Name) {
				out[w] = !genericWords[w]
			}
		}
	}
	return out
}

func addSynonyms(allowed map[string]bool, base []string) {
	for _, w := range base {
		allowed[w] = true
		for _, group := range roleSynonyms {
			if slices.Contains(group, w) {
				addAll(allowed, group)
			}
		}
	}
}

func addAll(allowed map[string]bool, words []string) {
	for _, w := range words {
		allowed[w] = true
	}
}

func factWords(g Group, f *Fact) map[string]bool {
	allowed := map[string]bool{}
	var base []string
	for _, c := range f.Columns {
		base = append(base, textWords(c)...)
		base = append(base, textWords(g.Table(f.Dataset).notes().Meaning[c])...)
	}
	addSynonyms(allowed, base)
	text := f.Question + " " + f.Finding + " " + f.Dataset
	for _, b := range f.Chart {
		text += " " + b.Label
	}
	addAll(allowed, textWords(text))
	return allowed
}

// KeepsMeaning is false when the worded question names a column of the
// group that the fact does not hold.
func KeepsMeaning(text string, g Group, f *Fact) bool {
	cols, allowed := columnWords(g), factWords(g, f)
	for _, w := range textWords(text) {
		if cols[w] && !allowed[w] {
			return false
		}
	}
	return true
}

func dropIdentifiers(text string) string {
	return identifierPattern.ReplaceAllString(text, " ")
}
