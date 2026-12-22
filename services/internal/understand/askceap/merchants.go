package askceap

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

// genericMerchantWords never pick a merchant code on their own: they appear in questions about anything.
var genericMerchantWords = []string{"and", "store", "station", "money", "seller", "shop"}

var letters = regexp.MustCompile(`\pL+`)

// sellerWords say that a question is about one kind of seller.
var sellerWords = regexp.MustCompile(`(?i)\b(sellers?|merchants?|shops?|stores?|retailers?|vendors?)\b`)

// IsMerchantColumn says whether a column holds merchant category codes.
func IsMerchantColumn(name string) bool {
	n := strings.ToLower(name)
	return n == "mcc" || strings.HasSuffix(n, "_mcc") || strings.Contains(n, "merchant_category")
}

// MerchantNames are the merchant codes CEAP names in words, as the Actions page names them.
func MerchantNames() map[string]string {
	out := map[string]string{}
	for code := range maps.Keys(cube.MerchantCodes()) {
		out[code] = cube.MerchantType(code)
	}
	return out
}

// singular folds a plural word to its singular, so that "books" and "pharmacies" match "book" and "pharmacy".
func singular(w string) string {
	switch {
	case strings.HasSuffix(w, "ies") && len(w) > 4:
		return w[:len(w)-3] + "y"
	case strings.HasSuffix(w, "s") && !strings.HasSuffix(w, "ss") && len(w) > 3:
		return w[:len(w)-1]
	}
	return w
}

func wordSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, w := range letters.FindAllString(strings.ToLower(text), -1) {
		out[singular(w)] = true
	}
	return out
}

// namedMerchants are the codes whose names share a word with the question, sorted.
func namedMerchants(text string) []string {
	asked := wordSet(text)
	var out []string
	for code, name := range cube.MerchantCodes() {
		for w := range wordSet(name) {
			if asked[w] && len(w) >= 3 && !slices.Contains(genericMerchantWords, w) {
				out = append(out, code)
				break
			}
		}
	}
	slices.Sort(out)
	return out
}

// codesInText are the merchant codes the question writes as numbers.
func codesInText(text string) []string {
	return regexp.MustCompile(`\b\d{4}\b`).FindAllString(text, -1)
}

// resolveMerchants maps the merchant words of the question to merchant codes through the names the Actions page uses,
// and puts exactly those codes in the plan's filter on the merchant code column. A code the model picked that the
// words do not name is dropped and said so; a code with no rows in the data is said so. A plan that filters on a
// code the question neither names in words nor writes as a number is refused.
func (c *Checked) resolveMerchants(text string, s *Scope) error {
	col, ok := c.merchantColumn()
	named := namedMerchants(text)
	if !ok {
		if len(named) > 0 && s.merchantTable() != "" && c.Table.Cube {
			return refuse("the question names %s, which only the merchant code column of table %s holds; use that table with a filter on it", namesOf(named), s.merchantTable())
		}
		return nil
	}
	written := codesInText(text)
	if len(named) == 0 {
		return c.checkUnnamedCodes(text, col, written)
	}
	want := slices.Concat(named, filterOut(written, named))
	slices.Sort(want)
	want = slices.Compact(want)
	present, absent := splitPresent(col, want)
	if len(present) == 0 {
		return refuse("the question names %s, but this data holds no rows with %s", namesOf(want), joinCodes(want))
	}
	picked := c.setMerchantFilter(col.Name, present)
	c.Notes = append(c.Notes, fmt.Sprintf("CEAP read the sellers in the question as merchant code %s, by the names the Actions page uses.", namesOf(present)))
	if dropped := filterOut(picked, want); len(dropped) > 0 {
		c.Notes = append(c.Notes, fmt.Sprintf("Not matched: %s, which the question's words do not name.", joinCodes(dropped)))
	}
	if len(absent) > 0 {
		c.Notes = append(c.Notes, fmt.Sprintf("No rows in this data for %s.", namesOf(absent)))
	}
	return nil
}

// checkUnnamedCodes refuses a question about one kind of seller that no merchant name holds, and a plan that filters
// on a merchant code the question does not write.
func (c *Checked) checkUnnamedCodes(text string, col Column, written []string) error {
	if slices.Contains(c.Plan.Groups, col.Name) {
		return nil
	}
	if len(written) == 0 && sellerWords.MatchString(c.withoutReadColumns(text)) {
		return refuse("the question names sellers that no merchant name of CEAP holds; CEAP names these sellers: %s", allMerchantNames())
	}
	for _, f := range c.Plan.Filters {
		if f.Column != col.Name {
			continue
		}
		for _, code := range filterCodes(f) {
			if !slices.Contains(written, code) {
				return refuse("the plan filters %s on %s, which the question names neither in words nor as a code; CEAP names these sellers: %s", col.Name, code, allMerchantNames())
			}
		}
	}
	return nil
}

// withoutReadColumns is the question without the words of the columns the plan groups or filters on: "merchant" in
// "which merchant state" names the merchant state column, not a kind of seller.
func (c *Checked) withoutReadColumns(text string) string {
	read := slices.Concat(c.Plan.Groups, filterColumns(c.Plan.Filters))
	for _, name := range read {
		col, _ := c.Table.Column(name)
		for _, phrase := range []string{col.Words, strings.ReplaceAll(name, "_", " ")} {
			if strings.Contains(phrase, " ") {
				text = regexp.MustCompile(`(?i)\b`+regexp.QuoteMeta(phrase)+`s?\b`).ReplaceAllString(text, " ")
			}
		}
	}
	return text
}

// setMerchantFilter puts exactly these codes in the plan's filter on the merchant code column and returns the codes
// the plan held before.
func (c *Checked) setMerchantFilter(column string, codes []string) []string {
	values := make([]any, 0, len(codes))
	for _, code := range codes {
		f, _ := strconv.ParseFloat(code, 64)
		values = append(values, f)
	}
	nf := Filter{Column: column, Op: "in", Value: values}
	if len(values) == 1 {
		nf = Filter{Column: column, Op: "=", Value: values[0]}
	}
	i := slices.IndexFunc(c.Plan.Filters, func(f Filter) bool { return f.Column == column })
	if i < 0 {
		c.Plan.Filters = append(slices.Clone(c.Plan.Filters), nf)
		return nil
	}
	picked := filterCodes(c.Plan.Filters[i])
	c.Plan.Filters[i] = nf
	return picked
}

func (c *Checked) merchantColumn() (Column, bool) {
	for _, col := range c.Table.Columns {
		if IsMerchantColumn(col.Name) && !col.Hidden {
			return col, true
		}
	}
	return Column{}, false
}

func (s *Scope) merchantTable() string {
	for i := range s.Tables {
		for _, col := range s.Tables[i].Columns {
			if IsMerchantColumn(col.Name) && !col.Hidden {
				return s.Tables[i].Name
			}
		}
	}
	return ""
}

func filterCodes(f Filter) []string {
	vals, ok := f.Value.([]any)
	if !ok {
		vals = []any{f.Value}
	}
	out := make([]string, 0, len(vals))
	for _, v := range vals {
		out = append(out, strings.TrimSuffix(sqlValue(v), ".0"))
	}
	return out
}

// splitPresent splits codes into those the column's known values hold and those they do not; with no known values,
// every code counts as present.
func splitPresent(col Column, codes []string) (present, absent []string) {
	if len(col.Values) == 0 {
		return codes, nil
	}
	for _, code := range codes {
		if slices.Contains(col.Values, code) {
			present = append(present, code)
		} else {
			absent = append(absent, code)
		}
	}
	return present, absent
}

func filterOut(list, drop []string) []string {
	var out []string
	for _, x := range list {
		if !slices.Contains(drop, x) {
			out = append(out, x)
		}
	}
	return out
}

func joinCodes(codes []string) string { return strings.Join(codes, ", ") }

func namesOf(codes []string) string {
	parts := make([]string, 0, len(codes))
	for _, code := range codes {
		parts = append(parts, code+" ("+cube.MerchantType(code)+")")
	}
	return strings.Join(parts, ", ")
}

func allMerchantNames() string {
	names := MerchantNames()
	return namesOf(slices.Sorted(maps.Keys(names)))
}
