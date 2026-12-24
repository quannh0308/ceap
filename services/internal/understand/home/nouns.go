package home

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

const (
	KindEntity    = "entity"
	KindEvent     = "event"
	KindLink      = "link"
	KindReference = "reference"

	MaxReferenceRows = 1000
)

var (
	shopNouns   = map[string]string{RoleOrders: "order", RoleLines: "order line", RoleProducts: "product", RoleCustomers: "customer", RoleReviews: "review"}
	tableWords  = map[string]string{"trans": "transaction", "txn": "transaction", "txns": "transaction", "disp": "account link", "order": "standing order"}
	vagueWords  = []string{"full", "history", "data", "raw", "all", "table", "main", "clean", "new", "old", "copy", "sample", "slice"}
	vagueNouns  = []string{"record", "records", "event", "events", "row", "rows", "entry", "entries", "data", "display", "occurrence", "step", "item"}
	vagueTwoWay = " or "
)

// findKind says what a table holds from its keys, time column and links, before any pack.
func findKind(t business.Table, links []business.Link) string {
	linkedTo, linksOut := 0, 0
	for _, l := range links {
		if l.To == t.Dataset {
			linkedTo++
		}
		if l.From == t.Dataset {
			linksOut++
		}
	}
	unique := len(t.Key) == 1 && keyDistinct(t) >= t.Rows
	switch {
	case t.Rows <= MaxReferenceRows && linkedTo > 0 && linksOut == 0:
		return KindReference
	case unique && linkedTo > 0:
		return KindEntity
	case linksOut >= 2 && len(t.Columns) <= linksOut+2:
		return KindLink
	case t.Time != "":
		return KindEvent
	}
	return KindEntity
}

func keyDistinct(t business.Table) int64 {
	if c, ok := t.Column(t.Key[0]); ok {
		return c.DistinctCount
	}
	return 0
}

// findNoun names one row of a table: a shop role with shop evidence, a word of the table's own name, the confirmed row noun, the key, else "row".
func findNoun(t business.Table, role string, shop bool, ids []string) string {
	if n := shopNouns[role]; shop && n != "" {
		return n
	}
	if n := nameWord(t.Dataset, ids); n != "" {
		return n
	}
	if t.Notes != nil {
		if n := cleanNoun(t.Notes.RowNoun); n != "" {
			return ownQualifier(t.Dataset, n)
		}
	}
	if len(t.Key) == 1 && strings.HasSuffix(t.Key[0], "_id") {
		return strings.ReplaceAll(strings.TrimSuffix(t.Key[0], "_id"), "_", " ")
	}
	return "row"
}

// TableNoun names one row of a table of a family with these table ids, without shop roles.
func TableNoun(t business.Table, ids []string) string { return findNoun(t, "", false, ids) }

func nameWord(id string, ids []string) string {
	if len(ids) < 2 {
		return ""
	}
	prefix := commonPrefix(ids)
	prefix = prefix[:strings.LastIndex(prefix, "_")+1]
	rest := strings.TrimPrefix(id, prefix)
	if rest == id || rest == "" || strings.Contains(rest, "_") {
		return ""
	}
	if w, ok := tableWords[rest]; ok {
		return w
	}
	if len(rest) < 3 || slices.Contains(vagueWords, rest) || strings.ContainsFunc(rest, func(r rune) bool { return !unicode.IsLetter(r) }) {
		return ""
	}
	return singular(rest)
}

// ownQualifier keeps the table's own name in a row noun read from elsewhere: when the noun's last word is the name's
// own last word, as "taxi trip" for fhv_trips, the name's other words qualify it instead ("FHV trip"). A word with no
// vowel reads as the letters it is.
func ownQualifier(id, noun string) string {
	words := strings.Split(strings.ToLower(id), "_")
	head := singular(words[len(words)-1])
	nounWords := strings.Fields(noun)
	if len(words) < 2 || nounWords[len(nounWords)-1] != head {
		return noun
	}
	var qual []string
	for _, w := range words[:len(words)-1] {
		switch {
		case slices.Contains(vagueWords, w) || strings.ContainsFunc(w, unicode.IsDigit):
		case !strings.ContainsAny(w, "aeiouy"):
			qual = append(qual, strings.ToUpper(w))
		default:
			qual = append(qual, w)
		}
	}
	if len(qual) == 0 {
		return noun
	}
	return strings.Join(append(qual, head), " ")
}

func cleanNoun(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if s == "" || strings.Contains(s, vagueTwoWay) {
		return ""
	}
	words := strings.Fields(s)
	for len(words) > 0 && slices.Contains(vagueNouns, words[len(words)-1]) {
		words = words[:len(words)-1]
	}
	if len(words) == 0 || len(words) > 2 {
		return ""
	}
	return strings.Join(words, " ")
}

func singular(w string) string {
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "sses"), strings.HasSuffix(w, "ches"), strings.HasSuffix(w, "shes"), strings.HasSuffix(w, "xes"):
		return w[:len(w)-2]
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss"):
		return w[:len(w)-1]
	}
	return w
}

// Plural is the noun for many rows, such as "transactions" or "taxi rides".
func Plural(noun string) string {
	if noun == "" {
		return "rows"
	}
	switch {
	case strings.HasSuffix(noun, "y") && !strings.ContainsAny(noun[len(noun)-2:len(noun)-1], "aeiou"):
		return noun[:len(noun)-1] + "ies"
	case strings.HasSuffix(noun, "s"), strings.HasSuffix(noun, "x"), strings.HasSuffix(noun, "ch"), strings.HasSuffix(noun, "sh"):
		return noun + "es"
	}
	return noun + "s"
}

// CountOf writes a count with its noun, such as "1 transaction" or "6,471 standing orders".
func CountOf(n int64, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return formatCount(n) + " " + Plural(noun)
}

// NounsKey holds the row nouns a person set for a family's tables.
func NounsKey(main string) string { return "NOUNS#" + main }

const nounsSK = "LATEST"

var nounText = regexp.MustCompile(`^[a-z][a-z ]{0,39}$`)

// ReadNouns reads the row nouns a person set, by dataset id.
func ReadNouns(ctx context.Context, b BlobStore, main string) (map[string]string, error) {
	out := map[string]string{}
	if b == nil {
		return out, nil
	}
	_, err := readBlob(ctx, b, NounsKey(main), nounsSK, &out)
	return out, err
}

// WriteNoun keeps the row noun a person set for one table, in lower case with single spaces.
func WriteNoun(ctx context.Context, b BlobStore, main, table, noun string, at time.Time) (map[string]string, error) {
	noun = strings.Join(strings.Fields(strings.ToLower(noun)), " ")
	if !nounText.MatchString(noun) {
		return nil, fmt.Errorf("noun %q: want 1 to 40 letters and spaces", noun)
	}
	all, err := ReadNouns(ctx, b, main)
	if err != nil {
		return nil, err
	}
	all[table] = noun
	body, err := json.Marshal(all)
	if err != nil {
		return nil, err
	}
	return all, b.PutBlob(ctx, NounsKey(main), nounsSK, body, at)
}

// SetNouns puts the person's row nouns over the ones CEAP found.
func (f *Family) SetNouns(nouns map[string]string) {
	for id, n := range nouns {
		if _, ok := f.Nouns[id]; ok && n != "" {
			f.Nouns[id] = n
		}
	}
}
