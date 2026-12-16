package need

import (
	"slices"
	"strings"
)

var ActionKinds = []Unlocker{{Name: "ask", Requires: []Requirement{{
	ID: "contact", What: "customer email or phone number", AnyOf: []string{"email", "phone", "mobile"},
	Why:    "CEAP cannot ask any customer anything without a way to reach them.",
	Column: "customer_email", Type: "string", Personal: true,
}}}}

type Proposal struct {
	What   string
	Why    string
	Column string
	Type   string
}

func ProposeNeeds(proposals []Proposal, cols []Column, existing []Need) []Need {
	var out []Need
	for _, p := range proposals {
		n, ok := buildProposed(p, cols)
		if !ok || len(out) == MaxProposed {
			continue
		}
		if slices.ContainsFunc(existing, func(e Need) bool { return e.ID == n.ID }) {
			continue
		}
		out = append(out, n)
	}
	return out
}

func buildProposed(p Proposal, cols []Column) (Need, bool) {
	column := strings.ToLower(strings.TrimSpace(p.Column))
	s := &Suggestion{Column: column, Type: cleanType(p.Type)}
	if column == "" || p.What == "" || p.Why == "" || hasColumn(cols, s) {
		return Need{}, false
	}
	return Need{ID: SourceProposed + ":" + normalize(column), Source: SourceProposed, What: p.What, Why: p.Why,
		Effect: Effect{Text: "Not measured: proposed by the language model."}, Suggested: s, Status: StatusProposed}, true
}

func cleanType(kind string) string {
	if slices.Contains([]string{"string", "number", "date", "boolean"}, kind) {
		return kind
	}
	return "string"
}
