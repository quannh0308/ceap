package brief

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

const (
	MaxDataGoals  = 5
	MaxExtraGoals = 2

	ActWatch       = "watch"
	ActReview      = "review"
	ActPhoto       = "photo"
	ActQuestion    = "question"
	ActWinBack     = "win_back"
	ActDataRequest = "data_request"
)

// Goal is a measurable aim with the outcome it is judged by, the actions that serve it and where it came from.
type Goal struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Source      string   `json:"source"`
	Act         string   `json:"act,omitempty"`
	Outcome     Outcome  `json:"outcome"`
	Facts       []string `json:"facts,omitempty"`
	Assumptions []string `json:"assumptions,omitempty"`
	Claims      []string `json:"claims,omitempty"`
	Columns     []string `json:"columns,omitempty"`
	Summary     string   `json:"summary,omitempty"`
	Origin      string   `json:"origin,omitempty"`
}

var actOfOutcome = map[string]string{brain.LowScore: ActWatch, brain.ReviewText: ActReview, brain.Repurchase: ActWinBack}

// Candidate is a goal another part of CEAP offers, such as a role pack, with its own label as a table and a condition.
type Candidate struct {
	Name        string
	Entity      string
	Label       string
	Table       string
	Condition   string
	HorizonDays int
	Rule        string
	Noun        string
	Act         string
	Source      string
	Origin      string
}

// CandidateGoal checks a candidate's label on its own and turns it into a goal, failed with the reason when the label is not accepted.
func CandidateGoal(f home.Family, p brain.Plan, c Candidate) Goal {
	g := Goal{ID: Slug(c.Name), Title: sentenceCase(c.Label), Source: cmpOr(c.Source, SourceData), Act: c.Act, Origin: c.Origin}
	o := Outcome{Name: g.ID, Label: c.Label, State: OutcomeLearnable}
	l, sql, err := CheckLabel(f, p, c.Table, c.Condition, c.HorizonDays)
	o.SQL = sql
	switch {
	case err != nil:
		o.State, o.Reason = OutcomeFailed, err.Error()
	case l.Key == "":
		o.State, o.Reason = OutcomeCannotLearn, noKeyReason(p)
	default:
		o.Spec = &l
	}
	g.Outcome = o
	g.Columns = conditionColumns(f, c.Table, c.Condition)
	return g
}

// DataGoals proposes CEAP's own goals from the outcomes the family supports, the facts it mined and offered candidates, best first.
func DataGoals(f home.Family, p brain.Plan, facts []business.Fact, actions []home.Action, candidates ...Candidate) []Goal {
	var out []Goal
	for n := range candidates {
		c := &candidates[n]
		out = append(out, CandidateGoal(f, p, *c))
	}
	for oi := range p.Outcomes {
		o := p.Outcomes[oi]
		if g, ok := outcomeGoal(f, o, facts); ok {
			out = append(out, g)
		}
	}
	if f.ShopActive() && !slices.ContainsFunc(out, func(g Goal) bool { return g.Act == ActWinBack }) {
		if g, ok := segmentGoal(f, facts); ok {
			out = append(out, g)
		}
	}
	out = append(slices.Concat(labelGoals(f), out), flagGoals(f, facts)...)
	if g, ok := fillGoal(actions); ok {
		out = append(out, g)
	}
	RankGoals(out, actions)
	return out[:min(len(out), MaxDataGoals)]
}

func outcomeGoal(f home.Family, o brain.Outcome, facts []business.Fact) (Goal, bool) {
	if o.Missing != "" {
		return Goal{}, false
	}
	s := f.Shop
	g := Goal{Source: SourceData, Act: actOfOutcome[o.Name], Outcome: Outcome{Name: o.Name, Label: o.Label, State: OutcomeBuiltIn}}
	switch o.Name {
	case brain.LowScore:
		g.ID, g.Title = "cut-bad-reviews", "Fewer bad reviews"
		g.Facts = pickFacts(facts, "relation", s.Score)
		g.Assumptions = []string{"A 1 or 2 star review is a bad review.", "A late delivery is something the shop can act on."}
		g.Columns = []string{s.Score, s.DeliveredAt, s.OrderKey}
	case brain.ReviewText:
		g.ID, g.Title = "more-reviews", "More reviews on products with none"
		g.Facts = pickFacts(facts, "target", s.Item)
		g.Assumptions = []string{"A review with text helps the next buyer more than stars alone.", "Asking the buyer is the cheapest way to get one."}
		g.Columns = []string{s.Item, s.OrderKey, s.Buyer}
	case brain.Repurchase:
		g.ID, g.Title = "more-repeat-buyers", "More repeat buyers"
		g.Facts = append(pickFacts(facts, "repeat", s.Person), pickFacts(facts, "segment", "")...)
		g.Assumptions = []string{"A second order within 180 days counts as a repeat.", personAssumption(s)}
		g.Columns = []string{s.Buyer, s.PeopleKey, s.Person}
	default:
		return Goal{}, false
	}
	return g, true
}

func personAssumption(s home.Shop) string {
	if s.Person != "" && s.Person != s.Buyer {
		return fmt.Sprintf("%s names one person; %s does not.", s.Person, s.Buyer)
	}
	return "Each buyer id names one person."
}

func segmentGoal(f home.Family, facts []business.Fact) (Goal, bool) {
	seg := pickFacts(facts, "segment", "")
	if len(seg) == 0 {
		return Goal{}, false
	}
	o := Outcome{Name: brain.Repurchase, Label: fmt.Sprintf("The buyer orders again within %d days", RepeatDays), State: OutcomeCannotLearn,
		Reason: RepeatReason(f, "an orders table with an order time")}
	return Goal{ID: "more-repeat-buyers", Title: "More repeat buyers", Source: SourceData, Act: ActWinBack, Outcome: o, Facts: seg,
		Assumptions: []string{"Customers who bought recently and often are worth keeping.", "Each customer id names one person."}}, true
}

// labelGoals turn each label column into a goal with its counts and the facts behind it; nothing learns until a person accepts it.
func labelGoals(f home.Family) []Goal {
	var out []Goal
	for i := range f.Labels {
		l := f.Labels[i]
		o := Outcome{Name: "label-" + l.Dataset + "-" + l.Column, Label: home.LabelTitle(f, l), State: OutcomeCannotLearn,
			Reason: "a label outcome is learned after a person accepts it", Examples: l.Rows, Positives: l.Positives, Basis: "profile"}
		if !l.Learnable() {
			o.Reason = fmt.Sprintf("%d positives, under %d, so it cannot be learned yet", l.Positives, business.MinLabelPositives)
		}
		g := Goal{ID: "learn-" + Slug(l.Column), Title: home.LabelTitle(f, l), Source: SourceData, Act: ActWatch, Outcome: o,
			Facts: []string{home.DescribeLabel(f, l) + "."}, Columns: []string{l.Column},
			Assumptions: []string{fmt.Sprintf("%s = %s marks a row worth catching.", l.Column, l.Positive)}}
		if l.Rule != "" {
			g.Assumptions = append(g.Assumptions, l.Rule+" is the source's own rule flag, the baseline a model must beat.")
		}
		for _, k := range l.Leakage {
			g.Assumptions = append(g.Assumptions, fmt.Sprintf("%s.%s is left out of the features: %s.", k.Dataset, k.Column, k.Reason))
		}
		out = append(out, g)
	}
	return out
}

func flagGoals(f home.Family, facts []business.Fact) []Goal {
	var out []Goal
	for i := range facts {
		x := &facts[i]
		if x.Kind != "relation" || len(x.Columns) == 0 || !isFlag(f, x.Dataset, x.Columns[0]) || isLabel(f, x.Columns[0]) {
			continue
		}
		col := x.Columns[0]
		id := "catch-" + Slug(col)
		if slices.ContainsFunc(out, func(g Goal) bool { return g.ID == id }) {
			continue
		}
		o := Outcome{Name: id, Label: fmt.Sprintf("The row has %s = 1", col), State: OutcomeCannotLearn,
			Reason: "CEAP's models learn order outcomes, and this family has no orders table with an order time"}
		out = append(out, Goal{ID: id, Title: flagTitle(col), Source: SourceData, Act: ActWatch, Outcome: o,
			Facts: []string{factText(x)}, Columns: []string{col}, Assumptions: []string{fmt.Sprintf("%s = 1 marks a row worth catching.", col)}})
	}
	return out
}

func isLabel(f home.Family, col string) bool {
	return slices.ContainsFunc(f.Labels, func(l business.Label) bool { return l.Column == col || l.Rule == col })
}

func isFlag(f home.Family, table, col string) bool {
	for _, t := range f.Tags {
		if t.Dataset == table && t.Column == col && t.Role == "flag" {
			return true
		}
	}
	for i := range f.Table(table).Columns {
		if c := &f.Table(table).Columns[i]; c.Name == col {
			return isBinary(c)
		}
	}
	return false
}

func isBinary(c *dataset.ColumnProfile) bool {
	return c.DistinctCount == 2 && c.Min != nil && c.Max != nil && *c.Min == "0" && *c.Max == "1"
}

func fillGoal(actions []home.Action) (Goal, bool) {
	var facts []string
	for n := range actions {
		a := &actions[n]
		if a.Kind == home.KindDataRequest && a.ID != home.ActionContact && a.Why != "" {
			facts = append(facts, a.Why)
		}
	}
	if !slices.ContainsFunc(actions, func(a home.Action) bool { return a.Kind == home.KindDataRequest && a.ID != home.ActionContact }) {
		return Goal{}, false
	}
	o := Outcome{Name: "complete-data", Label: "The empty columns get filled", State: OutcomeCannotLearn, Reason: "measured on the quality page, not learned"}
	return Goal{ID: "complete-data", Title: "Fill the empty columns", Source: SourceData, Act: ActDataRequest, Outcome: o, Facts: facts,
		Assumptions: []string{"The source owner can fill these columns."}}, true
}

func pickFacts(facts []business.Fact, kind, column string) []string {
	var out []string
	seen := map[string]bool{}
	for i := range facts {
		x := &facts[i]
		if x.Kind != kind || column != "" && !slices.Contains(x.Columns, column) || len(out) == 2 || seen[nearKey(x)] {
			continue
		}
		seen[nearKey(x)] = true
		out = append(out, factText(x))
	}
	return out
}

func nearKey(x *business.Fact) string {
	if len(x.Columns) < 2 {
		return x.Kind + "|" + x.Question
	}
	return x.Kind + "|" + x.Columns[0] + "|" + x.Columns[len(x.Columns)-1]
}

func factText(x *business.Fact) string {
	if x.Finding != "" {
		return x.Finding
	}
	return x.Question
}

func flagTitle(col string) string {
	if strings.HasPrefix(col, "is_") || strings.HasPrefix(col, "has_") {
		return "Catch more " + readable(col)
	}
	return "Catch more " + readable(col) + " rows"
}

func readable(col string) string {
	return strings.ReplaceAll(strings.TrimPrefix(strings.TrimPrefix(col, "is_"), "has_"), "_", " ")
}

// RankGoals orders goals by the expected value of their actions, then by the records they reach.
func RankGoals(goals []Goal, actions []home.Action) {
	slices.SortStableFunc(goals, func(a, b Goal) int {
		va, ra := goalWorth(a, actions)
		vb, rb := goalWorth(b, actions)
		return cmp.Or(cmp.Compare(vb, va), cmp.Compare(rb, ra))
	})
}

func goalWorth(g Goal, actions []home.Action) (value float64, reach int64) {
	served := ActionsFor(g, actions)
	for n := range served {
		a := &served[n]
		if a.ExpectedValue != nil {
			value = max(value, *a.ExpectedValue)
		}
		reach = max(reach, a.Count)
	}
	return value, reach
}

// ActionsFor lists the suggested actions that serve a goal.
func ActionsFor(g Goal, actions []home.Action) []home.Action {
	var out []home.Action
	for n := range actions {
		a := &actions[n]
		if serves(g.Act, a) || servesApp(g, a) {
			out = append(out, *a)
		}
	}
	return out
}

func serves(act string, a *home.Action) bool {
	switch act {
	case ActWatch:
		return a.Kind == "check"
	case ActReview:
		return a.ID == "campaign-reviews"
	case ActPhoto:
		return a.ID == "campaign-photos"
	case ActQuestion:
		return a.ID == "campaign-questions"
	case ActWinBack:
		return strings.HasPrefix(a.ID, home.SegmentPrefix)
	case ActDataRequest:
		return a.Kind == home.KindDataRequest && a.ID != home.ActionContact
	}
	return false
}

var outcomeOfAction = map[string]string{home.ActionWatchLate: brain.LowScore, "campaign-reviews": brain.ReviewText}

// MeasuresGoal says whether an action's expected value counts the goal's own outcome.
func MeasuresGoal(g Goal, a home.Action) bool {
	return outcomeOfAction[a.ID] == g.Outcome.Name
}

// MergeGoals puts the brief's feasible goals first, then at most two of CEAP's own, then the brief goals CEAP cannot measure.
func MergeGoals(fromBrief, fromData []Goal) []Goal {
	if len(fromBrief) == 0 {
		return fromData
	}
	var ready, blocked []Goal
	data := slices.Clone(fromData)
	for n := range fromBrief {
		g := fromBrief[n]
		g.Title = sentenceCase(plainGoal(g.Title))
		g.Outcome = CheckBaseRate(g.Outcome)
		if i := slices.IndexFunc(data, func(d Goal) bool { return sameGoal(g, d) }); i >= 0 {
			g = joinGoals(g, data[i])
			data = slices.Delete(data, i, i+1)
		}
		if g.Outcome.State == OutcomeFailed {
			blocked = append(blocked, g)
			continue
		}
		ready = append(ready, g)
	}
	return slices.Concat(ready, data[:min(len(data), MaxExtraGoals)], blocked)
}

func sameGoal(b, d Goal) bool {
	flag := strings.HasPrefix(d.ID, "catch-") && len(d.Columns) == 1 && slices.Contains(b.Columns, d.Columns[0])
	return flag || b.Outcome.Name == d.Outcome.Name || b.Act != "" && b.Act == d.Act
}

func joinGoals(b, d Goal) Goal {
	b.Source = SourceBoth
	b.Facts = slices.Concat(b.Facts, d.Facts)
	b.Columns = slices.Concat(b.Columns, d.Columns)
	b.Assumptions = d.Assumptions
	if b.Act == "" {
		b.Act = d.Act
	}
	cannot := b.Outcome.State == OutcomeFailed || b.Outcome.State == OutcomeCannotLearn
	if cannot && d.Outcome.State == OutcomeBuiltIn {
		if b.Outcome.Examples > 0 {
			b.Assumptions = append([]string{fmt.Sprintf("Your label cannot be learned (%s), so CEAP measures this goal by its own outcome: %s.", b.Outcome.Reason, d.Outcome.Label)}, b.Assumptions...)
		}
		b.Outcome = d.Outcome
	}
	return b
}

// GoalOf turns a checked goal claim into a goal.
func GoalOf(c Claim, o Outcome, f home.Family) Goal {
	act := c.Act
	if act == "" {
		act = actOfOutcome[o.Name]
	}
	g := Goal{ID: o.Name, Title: sentenceCase(c.Text), Source: SourceBrief, Act: act, Outcome: o, Claims: []string{c.ID}}
	if o.Spec != nil {
		g.Columns = append(g.Columns, o.Spec.Key)
		g.Columns = append(g.Columns, conditionColumns(f, o.Spec.Table, o.Spec.Condition)...)
	}
	if _, ok := actOfOutcome[o.Name]; ok {
		g.ID = Slug(c.Text)
	}
	return g
}

func conditionColumns(f home.Family, table, condition string) []string {
	var out []string
	for n := range f.Table(table).Columns {
		c := &f.Table(table).Columns[n]
		if mentions(condition, c.Name) {
			out = append(out, c.Name)
		}
	}
	return out
}

func sentenceCase(s string) string {
	s = strings.TrimRight(strings.TrimSpace(s), ".")
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}
