package check

import (
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

const (
	MaxNeeds      = 3
	FillableFloor = 0.8
)

// Fit is the cheapest action kind that can close a finding.
type Fit struct {
	Kind     string
	Label    string
	Reason   string
	Template string
	Goal     string
}

// Context is what the fit and the story read besides the findings.
type Context struct {
	RowNoun      string
	PIIColumns   []string
	KeyColumns   []string
	Templates    []string
	Cancellation string
	Expected     map[string]string
	// Empty says, per column, why its blanks are no gap: not collected, empty by design, or starting later.
	Empty map[string]string
	// Meanings holds each column's meaning label, so a page can name a column whose raw name split into fragments.
	Meanings map[string]string
}

var cancelCode = regexp.MustCompile(`^[Cc]\d+$`)

var fillTemplates = map[string]string{"description": "catalog-fill"}

func FindCancellations(findings []Finding) string {
	for i := range findings {
		f := &findings[i]
		if f.Kind != "pattern" || !isOrderColumn(f.Column) || len(f.Examples) == 0 {
			continue
		}
		if slices.IndexFunc(f.Examples, func(row map[string]string) bool { return !cancelCode.MatchString(row[f.Column]) }) < 0 {
			return f.Column
		}
	}
	return ""
}

func isOrderColumn(column string) bool {
	name := strings.ToLower(column)
	return strings.Contains(name, "invoice") || strings.Contains(name, "order")
}

func isQuantityColumn(column string) bool {
	name := strings.ToLower(column)
	return strings.Contains(name, "quantity") || strings.Contains(name, "qty")
}

func FitFinding(f Finding, c Context) Fit {
	if reason, ok := findExpected(f, c); ok {
		return Fit{Kind: "expected", Label: "Expected", Reason: reason}
	}
	switch f.Kind {
	case KindRule:
		return Fit{Kind: "fix", Label: "Fix", Reason: "These rows break an accepted rule; a data-fix program can correct or hold them.",
			Goal: fmt.Sprintf("Fix the %s values that break the accepted rule", humanName(f.Column))}
	case "not_empty":
		return fitEmpty(f, c)
	case "non_negative":
		return fitNegative(f, c)
	case "pattern":
		return fitPattern(f, c)
	case "unique_key", "fresh":
		return Fit{Kind: "fix", Label: "Fix", Reason: "This points to a load problem; a data-fix program can rerun or correct the load.",
			Goal: fmt.Sprintf("Fix the %s of %s so it holds again", f.Kind, humanName(f.Column))}
	case "volume":
		return Fit{Kind: "explain", Label: "Explain only", Reason: "Busy and quiet days are real; check them before you trust daily counts."}
	}
	return Fit{Kind: "hold", Label: "Hold", Reason: "These rows look unlike the rest; hold them for a person to review.",
		Goal: "Hold the unusual " + plural(c) + " for a person to review"}
}

func findExpected(f Finding, c Context) (string, bool) {
	if reason, ok := c.Expected[f.CheckID]; ok {
		return reason, true
	}
	if reason, ok := c.Empty[f.Column]; ok && f.Kind == "not_empty" {
		return reason, true
	}
	if IsRemainder(f) || (f.Kind != "pattern" && f.Kind != "non_negative" && f.Kind != KindExpected) {
		return "", false
	}
	reason, ok := c.Expected["column:"+f.Column]
	return reason, ok
}

func IsRemainder(f Finding) bool {
	return strings.HasSuffix(f.CheckID, RemainderSuffix)
}

func fitEmpty(f Finding, c Context) Fit {
	if slices.Contains(c.PIIColumns, f.Column) {
		return Fit{Kind: "explain", Label: "Explain only",
			Reason: fmt.Sprintf("With no %s there is no one to ask, so CEAP leaves these rows out of programs that ask people.", humanName(f.Column))}
	}
	goal := fmt.Sprintf("Fill the missing %s of %s", humanName(f.Column), plural(c))
	if f.Fillable != nil {
		return fitMeasured(f, c, goal)
	}
	if t := fillTemplates[strings.ToLower(f.Column)]; t != "" {
		reason := fmt.Sprintf("The %s template copies the %s from other %s of the same item, and asks the owner when there is none.", t, humanName(f.Column), plural(c))
		if !slices.Contains(c.Templates, t) {
			return Fit{Kind: "auto_fill", Label: "Auto-fill or Ask", Goal: goal, Reason: reason + " Install it from the App Store to start from the template."}
		}
		return Fit{Kind: "auto_fill", Label: "Auto-fill or Ask", Template: t, Goal: goal, Reason: reason}
	}
	return Fit{Kind: "ask", Label: "Ask", Goal: goal, Reason: fmt.Sprintf("Ask the owner of each record for the %s.", humanName(f.Column))}
}

func fitMeasured(f Finding, c Context, goal string) Fit {
	share := DescribeFillable(*f.Fillable)
	if *f.Fillable >= FillableFloor {
		fit := Fit{Kind: "auto_fill", Label: "Auto-fill", Goal: goal,
			Reason: fmt.Sprintf("CEAP can fill about %s of these from other rows of the same %s.", share, keyName(c))}
		if t := fillTemplates[strings.ToLower(f.Column)]; slices.Contains(c.Templates, t) {
			fit.Template = t
		}
		return fit
	}
	if len(c.PIIColumns) > 0 {
		return Fit{Kind: "ask", Label: "Ask", Goal: goal,
			Reason: fmt.Sprintf("Other rows fill only about %s of these right, so ask the person behind each record for the %s.", share, humanName(f.Column))}
	}
	return Fit{Kind: "explain", Label: "Explain only",
		Reason: fmt.Sprintf("Other rows fill only about %s of these right and there is no one to ask, so leave these rows out of programs that need the %s.", share, humanName(f.Column))}
}

func DescribeFillable(share float64) string {
	return fmt.Sprintf("%d%%", int(math.Round(share*100)))
}

func keyName(c Context) string {
	if len(c.KeyColumns) == 0 {
		return "item"
	}
	return humanName(c.KeyColumns[0])
}

func fitNegative(f Finding, c Context) Fit {
	if c.Cancellation != "" && isQuantityColumn(f.Column) {
		return Fit{Kind: "expected", Label: "Expected", Reason: cancelReason(c)}
	}
	return Fit{Kind: "fix", Label: "Fix", Goal: fmt.Sprintf("Fix the negative %s values", humanName(f.Column)),
		Reason: fmt.Sprintf("A negative %s is usually an entry or load error; a data-fix program can correct or hold it.", humanName(f.Column))}
}

func fitPattern(f Finding, c Context) Fit {
	if f.Column == c.Cancellation {
		return Fit{Kind: "expected", Label: "Expected", Reason: cancelReason(c)}
	}
	return Fit{Kind: "explain", Label: "Explain only",
		Reason: fmt.Sprintf("Values such as %s look like fees or notes, not the usual %s; mark them as expected or leave them out of programs.", exampleValue(f), humanName(f.Column))}
}

func cancelReason(c Context) string {
	return fmt.Sprintf("A %s that starts with C is a cancellation, and cancellations carry negative quantities.", humanName(c.Cancellation))
}

func exampleValue(f Finding) string {
	for _, row := range f.Examples {
		if v := row[f.Column]; v != "" {
			return v
		}
	}
	return "these"
}

func DescribeFinding(f Finding, c Context) string {
	rows, noun := formatCount(f.Failing), plural(c)
	col := humanName(f.Column)
	switch f.Kind {
	case "not_empty":
		return fmt.Sprintf("%s %s have no %s.", rows, noun, subjectName(f.Column))
	case "non_negative":
		if f.Reversed > 0 {
			return fmt.Sprintf("%s %s have a negative %s with no reversal code; %s more are reversals, not errors.", rows, noun, col, formatCount(f.Reversed))
		}
		return fmt.Sprintf("%s %s have a negative %s%s.", rows, noun, col, remainderNote(f))
	case "pattern":
		return fmt.Sprintf("%s %s have %s shaped unlike the others, such as %s%s.", rows, noun, withArticle(col), exampleValue(f), remainderNote(f))
	case "unique_key":
		return fmt.Sprintf("%s %s share their %s with another row.", rows, noun, col)
	case "volume":
		return fmt.Sprintf("%s %s fall on days with an unusual number of %s.", rows, noun, noun)
	case KindRelation:
		return fmt.Sprintf("%s %s have no matching row in %s (matched on %s).", rows, noun, f.Joined, col)
	}
	plain := f
	plain.Previous = nil
	return ExplainFinding(plain)
}

func BuildNeeds(findings []Finding, c Context) []string {
	ranked := slices.Clone(findings)
	slices.SortStableFunc(ranked, func(a, b Finding) int { return rankNeed(a, c) - rankNeed(b, c) })
	var out []string
	for i := range ranked {
		if len(out) == MaxNeeds {
			break
		}
		if _, ok := c.Empty[ranked[i].Column]; ok && ranked[i].Kind == "not_empty" || ranked[i].Kind == "anomaly" {
			continue
		}
		if text := describeNeed(ranked[i], c); text != "" && !slices.Contains(out, text) {
			out = append(out, text)
		}
	}
	return out
}

func rankNeed(f Finding, c Context) int {
	fit := FitFinding(f, c)
	switch {
	case fit.Kind == "auto_fill":
		return 0
	case f.Kind == "not_empty" || f.Kind == "unique_key":
		return 1
	case fit.Kind == "expected":
		return 2
	case f.Kind == "volume":
		return 4
	}
	return 3
}

func describeNeed(f Finding, c Context) string {
	noun := plural(c)
	switch {
	case f.Kind == "not_empty" && slices.Contains(c.PIIColumns, f.Column):
		return fmt.Sprintf("About %s %s (%s) has no %s, so CEAP can't ask anyone about those.", oneIn(f.Share), noun, formatCount(f.Failing), subjectName(f.Column))
	case f.Kind == "pattern" && f.Column == c.Cancellation:
		return fmt.Sprintf("%s %s are cancellations (the %s starts with C) and show negative quantities, which is expected.", formatCount(f.Failing), noun, humanName(f.Column))
	case f.Kind == "non_negative" && c.Cancellation != "" && isQuantityColumn(f.Column):
		return ""
	}
	if fit := FitFinding(f, c); fit.Kind == "expected" {
		return fmt.Sprintf("%s %s look odd but are expected, because %s", formatCount(f.Failing), noun, lowerFirst(fit.Reason))
	}
	return DescribeFinding(f, c)
}

func lowerFirst(text string) string {
	if len(text) < 2 || unicode.IsUpper(rune(text[1])) {
		return text
	}
	return strings.ToLower(text[:1]) + text[1:]
}

func withArticle(name string) string {
	if name != "" && strings.ContainsRune("aeiou", rune(name[0])) {
		return "an " + name
	}
	return "a " + name
}

func subjectName(column string) string {
	name := humanName(column)
	if trimmed := strings.TrimSuffix(name, " id"); trimmed != "" {
		return trimmed
	}
	return name
}

func oneIn(share float64) string {
	if share <= 0 {
		return "none of the"
	}
	n := math.Round(1 / share)
	if n <= 1 {
		return "every"
	}
	return fmt.Sprintf("1 in %d", int(n))
}

func (c Context) noun() string {
	if c.RowNoun == "" {
		return "row"
	}
	return c.RowNoun
}

func remainderNote(f Finding) string {
	if IsRemainder(f) {
		return ", and no accepted expected rule explains them"
	}
	return ""
}

func plural(c Context) string {
	noun := c.noun()
	head, tail := noun, ""
	for _, sep := range []string{" on ", " of ", " in ", " for ", " per "} {
		if i := strings.Index(noun, sep); i > 0 {
			head, tail = noun[:i], noun[i:]
			break
		}
	}
	if strings.HasSuffix(head, "s") {
		return noun
	}
	return head + "s" + tail
}
