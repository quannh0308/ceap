package check

import (
	"fmt"
	"slices"
	"strings"
)

const MaxUses = 3

// Use is one template that fits a dataset, with a plain sentence that says what it would do.
type Use struct {
	Template string
	Text     string
}

func ChooseUses(findings []Finding, c Context, columns []string) []Use {
	var out []Use
	if f := findFillable(findings, c); f != nil {
		out = append(out, Use{Template: "catalog-fill", Text: describeFill(*f, c)})
	}
	if hasContact(columns, c.PIIColumns) && hasColumnLike(columns, "review", "deliver") {
		out = append(out, Use{Template: "review-request", Text: "Ask customers for a review after their order is delivered (review-request)."})
	}
	if hasColumnLike(columns, "amount", "payment") && hasColumnLike(columns, "account", "orig", "card") {
		out = append(out, Use{Template: "fraud-check", Text: "Hold risky payments and ask the account holder before they are released (fraud-check)."})
	}
	if f := findFixable(findings, c); f != nil {
		out = append(out, Use{Template: "data-fix", Text: fmt.Sprintf("Send the %s %s with %s to the owner of the data to fix (data-fix).",
			formatCount(f.Failing), plural(c), describeBreak(*f))})
	}
	return out[:min(len(out), MaxUses)]
}

func findFillable(findings []Finding, c Context) *Finding {
	for i := range findings {
		f := &findings[i]
		if f.Kind == "not_empty" && f.Failing > 0 && fillTemplates[strings.ToLower(f.Column)] != "" && !slices.Contains(c.PIIColumns, f.Column) {
			return f
		}
	}
	return nil
}

func describeFill(f Finding, c Context) string {
	name := humanName(f.Column) + "s"
	if f.Fillable != nil && *f.Fillable < FillableFloor {
		return fmt.Sprintf("Fill the %s missing %s, from other %s where they agree and by asking the catalog owner for the rest (catalog-fill).",
			formatCount(f.Failing), name, plural(c))
	}
	return fmt.Sprintf("Fill the %s missing %s from other %s of the same %s (catalog-fill).", formatCount(f.Failing), name, plural(c), keyName(c))
}

func findFixable(findings []Finding, c Context) *Finding {
	for i := range findings {
		if findings[i].Failing > 0 && FitFinding(findings[i], c).Kind == "fix" {
			return &findings[i]
		}
	}
	return nil
}

func describeBreak(f Finding) string {
	switch f.Kind {
	case "unique_key":
		return "a repeated " + humanName(f.Column)
	case "non_negative":
		return "a negative " + humanName(f.Column)
	case "fresh":
		return "a stale " + humanName(f.Column)
	}
	return "a " + humanName(f.Column) + " that breaks an accepted rule"
}

func hasContact(columns, pii []string) bool {
	return slices.ContainsFunc(pii, func(p string) bool { return slices.Contains(columns, p) && isContact(p) })
}

func isContact(column string) bool {
	name := strings.ToLower(column)
	return strings.Contains(name, "customer") || strings.Contains(name, "email") || strings.Contains(name, "phone")
}

func hasColumnLike(columns []string, parts ...string) bool {
	return slices.ContainsFunc(columns, func(col string) bool {
		name := strings.ToLower(col)
		return slices.ContainsFunc(parts, func(p string) bool { return strings.Contains(name, p) })
	})
}

func MatchUses(points []string, uses []Use) []string {
	out := make([]string, len(uses))
	for i, u := range uses {
		out[i] = u.Text
		if j := slices.IndexFunc(points, func(p string) bool { return strings.Contains(p, "("+u.Template+")") }); j >= 0 {
			out[i] = points[j]
		}
	}
	return out
}
