package writeup

import (
	"cmp"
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
func pickLearnt(picked, facts []Fact, fits func([]Fact) bool) []Fact {
	sorted := slices.Clone(facts)
	slices.SortStableFunc(sorted, func(a, b Fact) int { return cmp.Compare(b.Score, a.Score) })
	out := slices.Clone(picked)
	for i := range sorted {
		f := &sorted[i]
		if len(out) == maxItems || slices.ContainsFunc(out, func(o Fact) bool { return overlaps(&o, f) }) || !fits(append(slices.Clone(out), *f)) {
			continue
		}
		out = append(out, *f)
	}
	return out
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
