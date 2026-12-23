package askceap

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// negationAsked says that a question asks to leave something out, so a filter that keeps all values but one may stand.
var negationAsked = regexp.MustCompile(`(?i)(\b(not|non|no|except|excluding|exclude[sd]?|other than|outside|without|besides|apart from|aside from|never|neither|nor)\b|n't\b)`)

// valueNamed says whether a question names a known value, in its own spelling or in the plain plural or singular of
// its last word: "airport zones" and "airports" both name Airports, "chip" names Chips.
func valueNamed(text, v string) bool {
	if len(v) < minNamedValue {
		return false
	}
	for _, form := range valueForms(v) {
		if len(form) >= minNamedValue && (containsWord(text, form) || containsWord(spelled(text), spelled(form))) {
			return true
		}
	}
	return false
}

func valueForms(v string) []string {
	head, last := "", v
	if i := strings.LastIndexAny(v, " -_"); i >= 0 {
		head, last = v[:i+1], v[i+1:]
	}
	forms := []string{v, head + singular(last)}
	if !strings.HasSuffix(strings.ToLower(last), "s") {
		forms = append(forms, v+"s", v+"es")
		if strings.HasSuffix(strings.ToLower(last), "y") && len(last) > 2 {
			forms = append(forms, head+last[:len(last)-1]+"ies")
		}
	}
	return forms
}

// knownValues are every value the profile holds for a column the plan reads, rare ones included, or nil when the
// profile does not hold them all.
func (c *Checked) knownValues(s *Scope, column string) []string {
	for _, col := range namedColumns(s, c) {
		if col.name == column {
			return col.values
		}
	}
	return nil
}

// checkBroadFilters refuses a plan that keeps rows by leaving values out, such as service zone not Boro Zone and not
// Yellow Zone, when the question asks for no exclusion: the values it lets in are not all the question named, so the
// answer counts rows the question never asked about. When the question names one of those values, the refusal says to
// filter on it.
func (c *Checked) checkBroadFilters(text string, s *Scope) error {
	if negationAsked.MatchString(text) {
		return nil
	}
	columns, excluded := c.excludedValues()
	for _, column := range columns {
		if err := c.checkAdmitted(text, column, excluded[column], c.knownValues(s, column)); err != nil {
			return err
		}
	}
	return nil
}

// excludedValues are the text values the plan's != filters leave out, by column, with the columns in plan order.
func (c *Checked) excludedValues() (columns []string, excluded map[string][]string) {
	excluded = map[string][]string{}
	for _, f := range c.Plan.Filters {
		_, isText := f.Value.(string)
		if f.Op != "!=" || !isText || f.Column == "kind" && c.Grain.ByKind {
			continue
		}
		if !slices.Contains(columns, f.Column) {
			columns = append(columns, f.Column)
		}
		excluded[f.Column] = append(excluded[f.Column], fmt.Sprint(f.Value))
	}
	return columns, excluded
}

// checkAdmitted refuses the values a column's != filters let in when the question does not name them all.
func (c *Checked) checkAdmitted(text, column string, excluded, known []string) error {
	var admitted, named []string
	for _, v := range known {
		if slices.ContainsFunc(excluded, func(x string) bool { return strings.EqualFold(x, v) }) {
			continue
		}
		admitted = append(admitted, v)
		if valueNamed(text, v) {
			named = append(named, v)
		}
	}
	if len(admitted) == 0 || len(admitted) == len(named) {
		return nil
	}
	lead := fmt.Sprintf("the plan keeps %s not %s, which lets in %s; the question never names %s",
		c.columnWords(column), strings.Join(excluded, " and not "), strings.Join(admitted, ", "), strings.Join(unnamed(admitted, named), ", "))
	if len(named) > 0 {
		return record("%s. The question names %s, a value of %s, so filter %s = %s", lead, strings.Join(named, " and "), column, column, named[0])
	}
	return record("%s. Filter on the values the question names, or reply cannot", lead)
}

func unnamed(all, named []string) []string {
	var out []string
	for _, v := range all {
		if !slices.Contains(named, v) {
			out = append(out, v)
		}
	}
	return out
}

// record is a refusal of a plan whose filters read other rows than the question names; the answer of the next plan
// says that CEAP's check refused the first one, and why.
func record(format string, args ...any) error {
	return &Refusal{Reason: fmt.Sprintf(format, args...), Record: true}
}

// checkNote is the line an answer shows when CEAP's check refused the model's first plan and answered from the next.
func checkNote(reason string) string {
	return "CEAP's check refused the first plan, so this answer is from the plan it checked next. The first plan was refused because " + strings.TrimSuffix(reason, ".") + "."
}

// namesValueAmong says whether a question names a value by a word that sets it apart from the column's other values:
// "zones" names no one of Boro Zone and Yellow Zone, since both hold the word zone. A value with no word of its own is
// named by any of its words, and a value with no word, such as N/A, only as it is written when the column's values are
// known; a value with no word on a column of unknown values, such as a month 2011-11, passes.
func namesValueAmong(low, v string, others []string) bool {
	words := valueWord.FindAllString(strings.ToLower(strings.ReplaceAll(v, "_", " ")), -1)
	if len(words) == 0 {
		return len(others) == 0 || strings.TrimSpace(v) == "" || containsWord(low, strings.TrimSpace(v))
	}
	shared := map[string]bool{}
	for _, o := range others {
		if strings.EqualFold(o, v) {
			continue
		}
		for _, w := range valueWord.FindAllString(strings.ToLower(strings.ReplaceAll(o, "_", " ")), -1) {
			shared[w] = true
		}
	}
	own := slices.DeleteFunc(slices.Clone(words), func(w string) bool { return shared[w] })
	if len(own) == 0 {
		own = words
	}
	for _, w := range own {
		if strings.Contains(low, singular(w)) || strings.Contains(spelled(low), spelled(singular(w))) {
			return true
		}
	}
	return false
}

// labelAsked says whether a filter picks the rows of the family's label, such as churn = true, or the rows without it,
// by the question's own word for that outcome or its opposite, which the plan quotes in the filter's asked field: "left"
// or "quit" for churn, "stayed" for no churn. The word must be in the question, so a plan cannot add the label to a
// question that never asks for it.
func (c *Checked) labelAsked(low string, f Filter) bool {
	if c.Table.Label == "" || f.Column != c.Table.Label || f.Op != "=" || strings.TrimSpace(f.Asked) == "" {
		return false
	}
	return namesWord(low, strings.ToLower(strings.TrimSpace(f.Asked)))
}

// labelNotes say how CEAP read the question's word for the label's outcome.
func (c *Checked) labelNotes(low string) []string {
	var out []string
	for _, f := range c.Plan.Filters {
		if c.labelAsked(low, f) && !namesColumn(low, f.Column) {
			out = append(out, fmt.Sprintf("CEAP read %q as %s %s, the outcome this family's label marks.", strings.TrimSpace(f.Asked), LabelWords(f.Column), valueText(f.Value)))
		}
	}
	return out
}

// dropAsked clears the question words the plan quoted on its filters, once the checks read them, so the same plan
// asked in other words reuses one answer.
func (c *Checked) dropAsked() {
	for i := range c.Plan.Filters {
		c.Plan.Filters[i].Asked = ""
	}
}

// negatedAsked says whether a != filter on one known text value is the question's own negated words for that value,
// which the plan quotes in the filter's asked field: "never reached the customer" is order status not delivered. The
// question must be negated and hold the quoted words, and the quote may name no other value of the column, so a plan
// cannot leave out a value the question never asks to leave out.
func (c *Checked) negatedAsked(low string, f Filter) bool {
	asked := strings.ToLower(strings.TrimSpace(f.Asked))
	col, ok := c.Table.Column(f.Column)
	v, text := f.Value.(string)
	if f.Op != "!=" || !text || asked == "" || !ok || col.Time || !slices.Contains(col.Values, v) || !negationAsked.MatchString(low) || !strings.Contains(low, asked) {
		return false
	}
	for _, o := range col.Values {
		if o != v && valueNamed(asked, o) {
			return false
		}
	}
	return true
}

// negatedNotes say how CEAP read the question's negated words for a value.
func (c *Checked) negatedNotes(low string) []string {
	var out []string
	for _, f := range c.Plan.Filters {
		if c.negatedAsked(low, f) && !valueNamed(low, fmt.Sprint(f.Value)) {
			out = append(out, fmt.Sprintf("CEAP read %q as %s not %s.", strings.TrimSpace(f.Asked), c.columnWords(f.Column), f.Value))
		}
	}
	return out
}
