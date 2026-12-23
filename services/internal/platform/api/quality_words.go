package api

import (
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

// qualityListIssue is CEAP's own check of the Quality list it is about to serve, for any family: a count whose noun
// does not fit its number ("1 problems"), and issues on different columns that read the same, so a reader cannot tell
// them apart. It is one CEAP issue, or none.
func qualityListIssue(family string, issues []gen.QualityIssue) []gen.QualityIssue {
	var hits []string
	labels := map[string]int{}
	for i := range issues {
		labels[strings.ToLower(strings.TrimSpace(issues[i].Label))]++
	}
	seen := map[string]bool{}
	for i := range issues {
		is := &issues[i]
		if is.Count == 1 && is.Unit != singularUnit(is.Unit) {
			hits = append(hits, fmt.Sprintf("%q counts 1 with the noun %q.", is.Label, is.Unit))
		}
		if l := strings.ToLower(strings.TrimSpace(is.Label)); labels[l] > 1 && !seen[l] {
			seen[l] = true
			hits = append(hits, fmt.Sprintf("%d issues read the same, %q, and do not name their columns.", labels[l], is.Label))
		}
	}
	if len(hits) == 0 {
		return nil
	}
	sev := "low"
	return []gen.QualityIssue{{Id: "quality-list-words", Label: "The Quality list: " + strings.Join(hits, " "), Dataset: family, Count: int64(len(hits)),
		Unit: countNoun(len(hits), "lines"), FixBy: "ceap", Severity: &sev}}
}

// singularUnit is the noun for one of a plural count noun: "problems" is "problem", "entries" is "entry".
func singularUnit(unit string) string {
	switch {
	case strings.HasSuffix(unit, "ies") && len(unit) > 3:
		return strings.TrimSuffix(unit, "ies") + "y"
	case strings.HasSuffix(unit, "sses"), strings.HasSuffix(unit, "ches"), strings.HasSuffix(unit, "shes"), strings.HasSuffix(unit, "xes"):
		return strings.TrimSuffix(unit, "es")
	case strings.HasSuffix(unit, "s") && !strings.HasSuffix(unit, "ss"):
		return strings.TrimSuffix(unit, "s")
	}
	return unit
}

// countNoun is a plural count noun that fits its number.
func countNoun(n int, plural string) string {
	if n == 1 {
		return singularUnit(plural)
	}
	return plural
}

// tidyIssues folds issues that say the same thing in the same unit into one with their counts added, such as one fit
// problem of two recipes with the same title, then gives each issue the count noun that fits its number, whatever
// check wrote it: 1 problem, 2 problems.
func tidyIssues(issues []gen.QualityIssue) []gen.QualityIssue {
	out := make([]gen.QualityIssue, 0, len(issues))
	at := map[string]int{}
	for i := range issues {
		is := &issues[i]
		key := strings.ToLower(strings.TrimSpace(is.Label)) + "#" + is.Unit + "#" + is.Dataset
		if j, ok := at[key]; ok && is.Of == nil && out[j].Of == nil {
			out[j].Count += is.Count
			continue
		}
		at[key] = len(out)
		out = append(out, *is)
	}
	for i := range out {
		if out[i].Count == 1 {
			out[i].Unit = singularUnit(out[i].Unit)
		}
	}
	return out
}
