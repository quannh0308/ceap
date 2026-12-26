package modelrecipe

import (
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

// Fit is CEAP's own check that a recipe can work as its title says, on any family: its score flow has a select rule
// it can run, its data rules leave rows its target can match, its select bar is one a score can meet, and every thing
// its title names is something the recipe learns, picks or reads. Problems keep the recipe from saving or going live;
// notes are places, times and groups the title names that no rule of the recipe uses.
func Fit(r Recipe, f Facts) (problems []Problem, notes []string) {
	train, _ := Settings[TrainSettings](r.Block(BlockTrain))
	finder, _, _ := strings.Cut(train.Model, "@")
	if slices.Contains(Finders, r.Purpose) || r.Unit.Kind == UnitDataset || slices.Contains(f.Finders, finder) {
		return nil, nil
	}
	problems = slices.Concat(selectFit(r), targetFit(r))
	gap, dropped := titleGap(r, f)
	if len(gap) > 0 {
		problems = append(problems, Problem{Field: "title", Reason: fmt.Sprintf("the title names %s, which this recipe does not learn and this data does not have; it learns %s",
			listOf(gap), Learns(r))})
	}
	if note := directionNote(r); note != "" {
		notes = append(notes, note)
	}
	if len(dropped) > 0 {
		notes = append(notes, fmt.Sprintf("The title names %s, but no rule of this recipe keeps to %s, so it picks from every place and time.",
			listOf(dropped), map[bool]string{true: "it", false: "them"}[len(dropped) == 1]))
	}
	return problems, notes
}

// FitWords says a recipe's Fit problems and notes in words, as the recipe page and the Quality page show them.
func FitWords(problems []Problem, notes []string) []string {
	out := make([]string, 0, len(problems)+len(notes))
	for _, p := range problems {
		out = append(out, strings.ToUpper(p.Reason[:1])+p.Reason[1:]+".")
	}
	return append(out, notes...)
}

func selectFit(r Recipe) []Problem {
	s, err := Settings[SelectSettings](r.Block(BlockSelect))
	if err != nil || r.Block(BlockSelect).Source == SourceCode {
		return nil
	}
	field := "blocks.select.settings"
	switch {
	case s.Rule == "":
		return []Problem{{Field: field + ".rule", Reason: "the select block names no rule, so the score flow cannot pick anyone"}}
	case s.Rule != SelectAtLeast && s.Rule != SelectAtMost:
		return nil
	case s.Threshold == nil:
		return []Problem{{Field: field + ".threshold", Reason: fmt.Sprintf("the %s rule names no bar, so it would pick only units scored exactly 0", ruleWords(s.Rule))}}
	}
	t := *s.Threshold
	never := t < 0 && s.Rule == SelectAtMost || r.Purpose == PurposeClassify && (t > 1 && s.Rule == SelectAtLeast || t <= 0 && s.Rule == SelectAtMost)
	if never {
		return []Problem{{Field: field + ".threshold", Reason: fmt.Sprintf("no score can be %s %g, so the select block can never pick anyone", ruleWords(s.Rule), t)}}
	}
	return nil
}

func ruleWords(rule string) string {
	return map[string]string{SelectAtLeast: "at least", SelectAtMost: "at most"}[rule]
}

var pinRule = regexp.MustCompile(`^\s*([A-Za-z_][A-Za-z0-9_]*)\s*(=|!=|<>)\s*'?([^'\s]+)'?\s*$`)

// targetFit finds a data rule that removes every row the target can match: a rule that keeps a column to one value
// while the target asks for another value of the same column, or that drops the value the target asks for.
func targetFit(r Recipe) []Problem {
	t, err := Settings[TargetSettings](r.Block(BlockTarget))
	if err != nil || t.Condition == "" {
		return nil
	}
	want := pinRule.FindStringSubmatch(t.Condition)
	if len(want) < 4 || want[2] != "=" {
		return nil
	}
	data, _ := Settings[DataSettings](r.Block(BlockData))
	filter, _ := Settings[FilterSettings](r.Block(BlockFilter))
	rules := slices.Concat([]NamedRule{{Name: "population", Rule: data.Population}}, data.Filters, filter.Rules)
	for _, rule := range rules {
		if part := removesTarget(rule.Rule, want); part != "" {
			return []Problem{{Field: "blocks.target.settings.condition", Reason: fmt.Sprintf("the data rule that keeps only rows %s leaves no row %s, so the recipe has no example of its outcome to learn from",
				plain.Rule(part), plain.Rule(strings.TrimSpace(t.Condition)))}}
		}
	}
	return nil
}

// removesTarget is the part of a rule that keeps a column to another value than the target asks for, or drops the
// value it asks for, or "" when no part does.
func removesTarget(rule string, want []string) string {
	for _, part := range strings.Split(strings.ReplaceAll(rule, " and ", " AND "), " AND ") {
		got := pinRule.FindStringSubmatch(part)
		if len(got) < 4 || !strings.EqualFold(got[1], want[1]) {
			continue
		}
		if same := sameValue(got[3], want[3]); got[2] == "=" && !same || got[2] != "=" && same {
			return strings.TrimSpace(part)
		}
	}
	return ""
}

func sameValue(a, b string) bool {
	fa, ea := strconv.ParseFloat(a, 64)
	fb, eb := strconv.ParseFloat(b, 64)
	if ea == nil && eb == nil {
		return fa == fb
	}
	return strings.EqualFold(a, b)
}

var (
	titleWord = regexp.MustCompile(`[A-Za-z]+`)
	// fitStop are words of any title that name no thing: grammar, horizon and ranking words.
	fitStop = words(`a an the of in on at to for by with within from into over under and or not no is are be will who which that
		this these those each every per all any its their his her our your my likely likelihood chance chances risk risky probability
		rank ranked ranking top bottom best most least more less highest lowest high low next last first new soon early late before
		after during ahead upcoming coming future today tomorrow tonight days day week weeks month months year years hour hours daily weekly monthly
		yearly minute minutes again still about around near up down out off get gets go goes going will would could should may might
		can predict prediction predicted forecast forecasts forecasting expect expected estimate find finds spot flag pick picks
		list score scores scored model learn who whose how much many number count total share rate when where what why`)
	// fitAct are the words of what a recipe does with its picks.
	fitAct = words(`text texts push pushes warn warns notify notifies alert alerts email emails tell message messages send sends
		remind reminds offer offers target targets reach contact call nudge nudges start starts shift shifts plan plans planning
		staff staffing prepare ready schedule route routes keep keeps win back save retain prevent stop note notes write writes
		written`)
	// fitSend are the words of a send that hands the list to a tool or an app.
	fitSend = map[string][]string{SendHandoff: words(`handoff hand campaign campaigns tool tools crm`), SourceCode: words(`app apps code`)}
	// fitPurpose are the words of what a purpose learns, whatever the data.
	fitPurpose = map[string][]string{PurposeRank: words(`value values worth spend spending revenue expected`),
		PurposeSegment: words(`group groups segment segments kind kinds cluster clusters`)}
	// fitOutcome are the everyday words of a learned outcome CEAP names by a column word.
	fitOutcome = map[string][]string{"churn": words(`leave leaves leaving left cancel cancels quit quits lose lost stay`),
		"fraud": words(`fraudulent scam scams risky suspicious`)}
	// fitSlot are times a title can name that a rule would have to keep to; such a word left unused is a note.
	fitSlot = words(`monday tuesday wednesday thursday friday saturday sunday mondays tuesdays wednesdays thursdays fridays
		saturdays sundays weekend weekends weekday weekdays morning mornings afternoon afternoons evening evenings night nights
		overnight midnight noon lunch lunchtime rush commute holiday holidays january february march april may june july august
		september october november december summer winter spring autumn fall`)
	unitNouns = map[string][]string{
		UnitZoneHour:   words(`zone zones hour hours place places area areas rides ride riders rider trips trip pickups pickup taxi taxis cab cabs drivers driver`),
		UnitCustomer:   words(`customer customers buyer buyers shopper shoppers client clients user users people person shop`),
		UnitSubscriber: words(`subscriber subscribers member members user users customer customers people line lines plan plans`),
		UnitCard:       words(`card cards cardholder cardholders payment payments transaction transactions holder holders`),
		UnitAccount:    words(`account accounts client clients holder holders loan loans borrower borrowers`),
		UnitOrder:      words(`order orders buyer buyers purchase purchases`),
		UnitTrip:       words(`trip trips ride rides rider riders journey journeys`),
		UnitRow:        words(`row rows record records entry entries`),
	}
	measureWords = map[string][]string{
		"rides": words(`busy busier busiest quiet quieter quietest demand rides ride trips trip pickups crowded peak peaks`),
		"speed": words(`slow slower slowest fast faster fastest traffic speed speeds congestion congested jam jams delay delays`),
	}
	labelWords = map[string][]string{
		LabelRepurchase: words(`order orders ordering ordered reorder reorders buy buys buying bought purchase purchases purchasing
			again repeat repeats return returns come back`),
		LabelPlan: words(`outcome outcomes`),
	}
)

func words(s string) []string { return strings.Fields(s) }

var (
	// belowZero is a target that keeps the rows whose count or amount is below zero, as a return or refund line reads.
	belowZero = regexp.MustCompile(`(?i)\b\w+\s*<\s*0(\.0+)?\b`)
	// belowZeroWords are the everyday words of a row with a count or amount below zero.
	belowZeroWords = words(`return returns returned refund refunds refunded negative credit credited reversed reversal`)
)

// titleGap splits the title's words that no part of the recipe accounts for: thing words the recipe does not learn and
// the data does not have, and place and time words no rule of the recipe keeps to.
func titleGap(r Recipe, f Facts) (gap, dropped []string) {
	known, values := fitVocabulary(r, f), vocabulary{}
	values.add(f.Values...)
	rules := ruleText(r)
	for _, w := range titleWord.FindAllString(r.Title, -1) {
		low := strings.ToLower(w)
		if known.has(low) || len(low) < 3 || strings.Contains(rules, low) {
			continue
		}
		if slices.Contains(fitSlot, low) || values.has(low) {
			dropped = append(dropped, w)
		} else {
			gap = append(gap, low)
		}
	}
	return gap, dropped
}

// fitVocabulary is every word a recipe accounts for: CEAP's own words for its units, purposes, outcomes, measures and
// sends, the family's columns and its own words for them, and the recipe's target.
func fitVocabulary(r Recipe, f Facts) vocabulary {
	known := vocabulary{}
	add := known.add
	add(f.Words...)
	add(fitStop...)
	add(fitAct...)
	add(unitNouns[r.Unit.Kind]...)
	add(r.Unit.Kind, r.Purpose)
	for t, cols := range f.Columns {
		add(t)
		add(cols...)
	}
	t, _ := Settings[TargetSettings](r.Block(BlockTarget))
	add(t.Condition, t.Column, t.Label, t.Match)
	add(labelWords[t.Label]...)
	if belowZero.MatchString(t.Condition) {
		add(belowZeroWords...)
	}
	if t.PlanOutcome != nil {
		add(t.PlanOutcome.Label, t.PlanOutcome.Noun, t.PlanOutcome.Name, t.PlanOutcome.Rule)
	}
	for _, m := range t.Measures {
		add(m)
		add(measureWords[m]...)
	}
	for word, outcome := range fitOutcome {
		if known.has(word) {
			add(outcome...)
		}
	}
	add(fitPurpose[r.Purpose]...)
	send, _ := Settings[SendSettings](r.Block(BlockSend))
	add(fitSend[send.Kind]...)
	add(send.Route)
	for _, b := range r.Blocks {
		add(fitSend[b.Source]...)
	}
	return known
}

// ruleText is every rule the recipe keeps to, lower-cased, so a title word a rule uses is not a dropped word.
func ruleText(r Recipe) string {
	data, _ := Settings[DataSettings](r.Block(BlockData))
	filter, _ := Settings[FilterSettings](r.Block(BlockFilter))
	sel, _ := Settings[SelectSettings](r.Block(BlockSelect))
	parts := []string{data.Population, sel.Group}
	for _, rule := range slices.Concat(data.Filters, filter.Rules) {
		parts = append(parts, rule.Name, rule.Rule)
	}
	return strings.ToLower(strings.Join(parts, " "))
}

// vocabulary is a set of word stems with their first five letters, so delivered meets deliveries.
type vocabulary map[string]bool

func (v vocabulary) add(ws ...string) {
	for _, w := range ws {
		for _, part := range titleWord.FindAllString(strings.ToLower(w), -1) {
			s := stem(part)
			v[s] = true
			if len(s) >= 5 {
				v[s[:5]+"*"] = true
			}
		}
	}
}

func (v vocabulary) has(w string) bool {
	s := stem(strings.ToLower(w))
	return v[s] || len(s) >= 5 && v[s[:5]+"*"]
}

// stem cuts the endings that make one word several, so churned meets churn and buyers meets buyer.
func stem(w string) string {
	if len(w) > 4 && strings.HasSuffix(w, "ies") {
		return strings.TrimSuffix(w, "ies") + "y"
	}
	for _, end := range []string{"ing", "ed", "es", "s"} {
		if len(w) > len(end)+3 && strings.HasSuffix(w, end) {
			return strings.TrimSuffix(w, end)
		}
	}
	return w
}

func listOf(items []string) string {
	if len(items) < 2 {
		return strings.Join(items, "")
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// Learns says in a few words what a recipe learns, from its target block, for a line that names it.
// TargetWords is the sentence a recipe's target block says, "It learns which buyers order again within 90 days.", as
// a Models row states what the model does.
func TargetWords(r Recipe) string {
	for _, w := range Words(r) {
		if w.Block == BlockTarget {
			return w.Sentence
		}
	}
	return "It learns what its target block names."
}

func Learns(r Recipe) string {
	for _, w := range Words(r) {
		if w.Block == BlockTarget {
			s := strings.TrimSuffix(w.Sentence, ".")
			if _, rest, ok := strings.Cut(s, "learns "); ok {
				return rest
			}
			s = strings.TrimPrefix(s, "It ")
			return strings.ToLower(s[:1]) + s[1:]
		}
	}
	return "what its target block names"
}

var (
	highWords = words(`busy busier busiest fast faster fastest most top highest best largest biggest`)
	lowWords  = words(`quiet quieter quietest slow slower slowest least lowest worst smallest fewest`)
)

// directionNote says when the select block picks the other way than the title asks: a title that asks for the busiest
// picked by a rule that also or only picks the slowest, or the other way round.
func directionNote(r Recipe) string {
	s, _ := Settings[SelectSettings](r.Block(BlockSelect))
	high, low := false, false
	for _, w := range titleWord.FindAllString(strings.ToLower(r.Title), -1) {
		high, low = high || slices.Contains(highWords, w), low || slices.Contains(lowWords, w)
	}
	picksHigh := slices.Contains([]string{SelectTopN, SelectTopNPerGroup, SelectAtLeast, SelectPeak}, s.Rule)
	picksLow := slices.Contains([]string{SelectBottomN, SelectBottomNGroup, SelectAtMost, SelectPeak}, s.Rule)
	hi, lo := Direction(r)
	if s.Rule == SelectPeak {
		hi, lo = "busiest", "slowest"
	}
	switch {
	case high && !low && picksLow:
		return fmt.Sprintf("The title asks for the %s, but the select block also picks the %s.", hi, lo)
	case low && !high && picksHigh:
		return fmt.Sprintf("The title asks for the %s, but the select block also picks the %s.", lo, hi)
	}
	return ""
}
