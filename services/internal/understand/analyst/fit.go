package analyst

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

// Refused is an idea that never reached a check: it reads a measure, table or grain the brief does not offer.
type Refused struct {
	Claim  string `json:"claim"`
	Reason string `json:"reason"`
}

var plainLabel = regexp.MustCompile(`^[a-z_][a-z0-9_]*$`)

// nameLabels gives every plan measure a plain label of its own: the label is only the answer's column name, so a
// label in words never makes an idea uncheckable.
func nameLabels(ideas []Idea) {
	for i := range ideas {
		for j := range ideas[i].Checks {
			if p := ideas[i].Checks[j].Plan; p != nil {
				labelPlan(p)
			}
		}
	}
}

// labelPlan renames the measure labels of one plan that are not plain or repeat, and the orders that name them.
func labelPlan(p *askceap.Plan) {
	names, seen := map[string]string{}, map[string]bool{}
	for k := range p.Measures {
		old := p.Measures[k].Name
		if !plainLabel.MatchString(old) || seen[old] {
			names[old] = fmt.Sprintf("m%d", k+1)
			p.Measures[k].Name = names[old]
		}
		seen[p.Measures[k].Name] = true
	}
	for k := range p.Order {
		if n, ok := names[p.Order[k].Column]; ok {
			p.Order[k].Column = n
		}
	}
	for k := range p.Filters {
		p.Filters[k].Value = listValue(p.Filters[k].Op, p.Filters[k].Value)
	}
}

// listValue reads a between value written as one text, such as "0,3", as the two values it means.
func listValue(op string, v any) any {
	s, ok := v.(string)
	if !ok || op != "between" || strings.Count(s, ",") != 1 {
		return v
	}
	parts := strings.Split(s, ",")
	out := make([]any, len(parts))
	for i, p := range parts {
		out[i] = strings.TrimSpace(p)
	}
	return out
}

// misfit says why an idea reads something the brief does not offer, or "" when every plan of it reads a table in the
// brief, a grain of that table and measures from that table's list.
func (b *Brief) misfit(idea Idea) string {
	for _, c := range idea.Checks {
		if c.Plan == nil {
			continue
		}
		if why := b.planMisfit(c.Plan); why != "" {
			return why
		}
	}
	return ""
}

func (b *Brief) planMisfit(p *askceap.Plan) string {
	i := slices.IndexFunc(b.Tables, func(t BriefTable) bool { return t.Name == p.Table })
	if i < 0 {
		return fmt.Sprintf("table %q is not in the brief's tables", p.Table)
	}
	t := &b.Tables[i]
	if t.Cube && len(t.Grains) > 0 && !slices.ContainsFunc(t.Grains, func(g BriefGrain) bool { return g.Name == p.Grain }) {
		return fmt.Sprintf("grain %q is not one of %s's grains", p.Grain, t.Name)
	}
	for _, m := range p.Measures {
		if !slices.Contains(t.Measures, m.Measure) {
			return fmt.Sprintf("measure %q is not in %s's measures list", m.Measure, t.Name)
		}
	}
	for _, f := range p.Filters {
		if t.Cube && !strings.Contains(f.Column, ".") && !t.keeps(f.Column) {
			return fmt.Sprintf("column %q is not a key of any of %s's grains", f.Column, t.Name)
		}
	}
	return ""
}

func (t *BriefTable) keeps(column string) bool {
	return slices.ContainsFunc(t.Grains, func(g BriefGrain) bool { return slices.Contains(g.Keys, column) })
}

// fitIdeas keeps the ideas the brief can check and returns the others with why; the reasons are what a repair asks the
// model to fix.
func (b *Brief) fitIdeas(ideas []Idea) (kept []Idea, refused []Refused) {
	for _, idea := range ideas {
		if why := b.misfit(idea); why != "" {
			refused = append(refused, Refused{Claim: idea.Claim, Reason: why})
			continue
		}
		kept = append(kept, idea)
	}
	return kept, refused
}

func refusedText(refused []Refused) string {
	lines := make([]string, len(refused))
	for i, r := range refused {
		lines[i] = fmt.Sprintf("- %q: %s", r.Claim, r.Reason)
	}
	return "These ideas read what the brief does not offer; copy every table, grain and measure from the brief's \"tables\" exactly:\n" +
		strings.Join(lines, "\n")
}
