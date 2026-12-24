package writeup

import (
	"cmp"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strings"
)

const (
	leverSetPrice = "set_price"
	priceSetter   = "the price setter"
	maxItems      = 3
	sameShared    = 3
)

// pickLearnt adds to picked the best facts by score that still fit, at most one per metric and one per source record.
func pickLearnt(picked, facts []Fact, fits func([]Fact) bool, drop func(key, why string)) []Fact {
	sorted := slices.Clone(facts)
	slices.SortStableFunc(sorted, func(a, b Fact) int { return cmp.Compare(b.Score, a.Score) })
	out := slices.Clone(picked)
	for i := range sorted {
		f := &sorted[i]
		if len(out) == maxItems || slices.ContainsFunc(out, func(o Fact) bool { return overlaps(&o, f) }) {
			continue
		}
		if j := slices.IndexFunc(out, func(o Fact) bool { return sameGroup(&o, f) != "" }); j >= 0 {
			recordDrop(drop, f.Key, selfCheckPrefix+"it describes the same group as another line ("+sameGroup(&out[j], f)+")")
			continue
		}
		if fits(append(slices.Clone(out), *f)) {
			out = append(out, *f)
		} else if g, ok := firstClause(*f); ok && fits(append(slices.Clone(out), g)) {
			out = append(out, g)
		} else if g, _ := cutClause(*f); g != "" && CountMismatch(g) != "" {
			recordDrop(drop, f.Key, selfCheckPrefix+"cut to fit, "+CountMismatch(g))
		}
	}
	return out
}

func recordDrop(drop func(key, why string), key, why string) {
	if drop != nil {
		drop(key, why)
	}
}

// groupCount is a count of rows or units a line states for its group: a number with a thousands comma or of five
// digits or more, not a total after "of", so a year or a share is never one.
var groupCount = regexp.MustCompile(`(?:^|[^\w,.])(\d{1,3}(?:,\d{3})+|\d{5,})\b`)

// sameGroup is the group count two lines share, else a group both name with a value both state for it, list items
// included, or empty: two lines that describe the same group describe one finding.
func sameGroup(a, b *Fact) string {
	counts := func(text string) []string {
		var out []string
		for _, m := range groupCount.FindAllStringSubmatchIndex(text, -1) {
			if !strings.HasSuffix(text[:m[2]], "of ") {
				out = append(out, text[m[2]:m[3]])
			}
		}
		return out
	}
	other := counts(a.Text)
	for _, n := range counts(b.Text) {
		if slices.Contains(other, n) {
			return n
		}
	}
	return sameListGroup(a, b)
}

// firstClause is a fact cut to its first clause, so a line that does not fit the budget whole can still say its
// main number; false when the cut would lose a keep word or there is no clause to cut.
func firstClause(f Fact) (Fact, bool) {
	clause, ok := cutClause(f)
	if !ok {
		return f, false
	}
	low := strings.ToLower(clause)
	for _, k := range f.Keep {
		if !strings.Contains(low, k) {
			return f, false
		}
	}
	f.Text, f.Base = clause, clause
	return f, true
}

// cutClause is a fact's first clause and whether a line may be cut to it: its brackets close and, when it announces a
// count, it lists that many items. The clause is returned even when the cut is refused, so a refusal can say why.
func cutClause(f Fact) (string, bool) {
	clause, _, ok := strings.Cut(f.Text, "; ")
	if !ok {
		return "", false
	}
	clause = strings.TrimSuffix(clause, ".") + "."
	return clause, strings.Count(clause, "(") == strings.Count(clause, ")") && CountMismatch(clause) == ""
}

// skipFacts are the finder skips, which fill Learnt only when the facts leave room.
func skipFacts(skips []Skip) []Fact {
	var out []Fact
	for _, s := range skips {
		out = append(out, newFact("skip:"+s.Finder, "skip", SectionLearnt, s.Reason))
	}
	return out
}

func overlaps(a, b *Fact) bool {
	return a.Key == b.Key || a.Metric != "" && a.Metric == b.Metric || sameNumbers(a, b)
}

// Measured is one live forecast recipe's measured error on this data, from its judge output: per band of days ahead,
// the WAPE of the model and its gain over the same hour a week earlier.
type Measured struct {
	Recipe  string         `json:"recipe"`
	Measure string         `json:"measure"`
	Unit    string         `json:"unit"`
	Bands   []MeasuredBand `json:"bands"`
	Passed  bool           `json:"passed"`
	Link    string         `json:"link,omitempty"`
	// Ranked is a live model that ranks its units, such as buyers likely to order again, with how well it ranks.
	Ranked *Ranked `json:"ranked,omitempty"`
}

// Ranked is how well a live ranking model orders its units on held-out data, against CEAP's rule for the same target.
type Ranked struct {
	Title   string  `json:"title"`
	AUC     float64 `json:"auc"`
	RuleAUC float64 `json:"ruleAuc"`
}

// RankedText says a live ranking model's measured result: of 100 pairs of one unit that has the outcome and one that
// has not, how many it orders right, against the rule.
func RankedText(r *Ranked) string {
	title := strings.TrimSuffix(strings.TrimSpace(r.Title), ".")
	return fmt.Sprintf("Measured on your data, the live model for %q orders %.0f of 100 pairs right, against %.0f for CEAP's rule.",
		title, math.Round(100*r.AUC), math.Round(100*r.RuleAUC))
}

// MeasuredBand is one band of days ahead, such as "1-7", with its WAPE and gain as shares.
type MeasuredBand struct {
	Days string  `json:"days"`
	WAPE float64 `json:"wape"`
	Gain float64 `json:"gain"`
}

// measuredScore puts a measured forecast ahead of the observed facts, since it is the only fact checked on this data.
const measuredScore = 3

// measuredFacts states each live forecast recipe's measured error as its own fact; the practice it backs stays not
// checked, because only a real pair measure of sent pushes checks a practice.
func measuredFacts(in *Inputs) []Fact {
	var out []Fact
	for i := range in.Measured {
		m := &in.Measured[i]
		text := MeasuredText(m)
		switch {
		case m.Ranked != nil:
			text = RankedText(m.Ranked)
		case len(m.Bands) == 0:
			continue
		}
		f := newFact("measured:"+m.Recipe, "measured", SectionLearnt, text)
		f.Metric, f.Strength, f.Link, f.Score = "measured:"+m.Measure, StrengthModel, linkOr(m.Link, "#models"), measuredScore
		if m.Ranked == nil {
			f.ReadAs = MeasuredMore(m)
		}
		out = append(out, f)
	}
	return out
}

// MeasuredText says a measured forecast in words an owner reads at a glance, one result: its first horizon, such as
// "Measured on your data, the rides forecast for days 1 to 7 is off by 18.3% a zone-hour, 24.1% better than the same
// hour a week earlier." The other horizons go to MeasuredMore, the line's fold.
func MeasuredText(m *Measured) string {
	if !m.Passed {
		return fmt.Sprintf("Measured on your data, the %s forecast did not beat the same hour a week earlier, so it uses that pattern.", m.Measure)
	}
	if len(m.Bands) == 0 {
		return ""
	}
	b := m.Bands[0]
	return fmt.Sprintf("Measured on your data, the %s forecast for days %s is off by %.1f%% a %s, %.1f%% better than the same hour a week earlier.",
		m.Measure, strings.Replace(b.Days, "-", " to ", 1), 100*b.WAPE, m.Unit, 100*b.Gain)
}

// MeasuredMore says the forecast's other horizons, for the learnt line's fold.
func MeasuredMore(m *Measured) string {
	if !m.Passed || len(m.Bands) < 2 {
		return ""
	}
	var parts []string
	for _, b := range m.Bands[1:] {
		parts = append(parts, fmt.Sprintf("for days %s it is off by %.1f%%, %.1f%% better", strings.Replace(b.Days, "-", " to ", 1), 100*b.WAPE, 100*b.Gain))
	}
	return upperFirst(strings.Join(parts, "; ")) + "."
}

// suggestFacts turns the business actions into suggestions, each with the practice that pulls the same lever.
func suggestFacts(in *Inputs) []Fact {
	var out []Fact
	for i := range in.Actions {
		a := in.Actions[i]
		p := practiceFor(in.Practices, a.Lever)
		text := strings.TrimSuffix(a.Title, ".") + "."
		if p != nil && p.Lever == leverSetPrice && p.Setter == SetterNotYou && p.SetterName != "" {
			a.Who = "the " + strings.TrimPrefix(p.SetterName, "the ")
			text = strings.Replace(text, priceSetter, a.Who, 1)
		}
		if p != nil && p.Data == DataNotChecked {
			text += " Industry practice, not checked on your data."
		}
		f := newFact("action:"+a.ID, "action", SectionSuggests, text)
		f.Text, f.Strength, f.Action = text, strengthOr(a.Strength), &a
		if p != nil {
			f.Practice, f.Source = &PracticeState{Data: p.Data, Setter: actionSetter(p, a.Who), SetterName: p.SetterName}, p.Source
		}
		out = append(out, f)
	}
	if f, ok := copiesSuggestion(in); ok {
		out = append(out, f)
	}
	slices.SortStableFunc(out, compareSuggestions)
	return out
}

// actionSetter is who sets a suggested action's lever: the price setter the playbook names, else the action's owner,
// so an action the reader owns never reads as not their call, and one another person owns never reads as theirs.
func actionSetter(p *Practice, who string) string {
	if p.SetterName != "" {
		return p.Setter
	}
	if strings.HasPrefix(strings.ToLower(who), "you") {
		return SetterYou
	}
	return SetterNotYou
}

func practiceFor(ps []Practice, lever string) *Practice {
	i := slices.IndexFunc(ps, func(p Practice) bool { return lever != "" && p.Lever == lever })
	if i < 0 {
		return nil
	}
	return &ps[i]
}

// compareSuggestions keeps the order the Actions page shows: a chore on the data first (its counts read wrong until it
// is done), then the actions by their rank there.
func compareSuggestions(a, b Fact) int {
	return cmp.Or(
		cmp.Compare(boolRank(a.Action.Kind != KindChore), boolRank(b.Action.Kind != KindChore)),
		cmp.Compare(a.Action.Rank, b.Action.Rank),
	)
}

func boolRank(b bool) int {
	if b {
		return 1
	}
	return 0
}

// sameNumbers is two facts that share sameShared or more numbers: two records of one result, such as the story's
// level shares and the asked log levels.
func sameNumbers(a, b *Fact) bool {
	shared := 0
	for _, n := range numberToken.FindAllString(b.Text, -1) {
		if len(n) > 1 && slices.Contains(numberToken.FindAllString(a.Text, -1), n) {
			shared++
		}
	}
	return shared >= sameShared
}
