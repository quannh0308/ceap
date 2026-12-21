package cube

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

const (
	AskPersonal = "ask"
	AskRoute    = "route"
	AskNone     = "none"

	KindGuidance  = "guidance"
	KindRoute     = "route"
	KindAsk       = "ask"
	KindReview    = "review"
	KindPlan      = "plan"
	KindPriceTest = program.KindPriceTest

	EffectUnknown = "Effect unknown, needs a test."
	MaxActions    = 5
)

var (
	personColumn  = regexp.MustCompile(`(?i)(customer|client|subscriber|account|user|member|rider|passenger|person|name_?orig|name_?dest|patient|student)`)
	contactColumn = regexp.MustCompile(`(?i)^(e_?mail|email_address|phone|phone_number|mobile|mobile_number|msisdn|contact|contact_email|contact_phone)(__h)?$`)
)

// AskCheck is who CEAP can ask in a family's data: a person key and a contact column mean a personal ask with a
// holdout, a key alone means Route to the owner's system, and no key means what is possible and what is not.
type AskCheck struct {
	Mode        string   `json:"mode"`
	PersonKey   string   `json:"personKey,omitempty"`
	Contact     string   `json:"contact,omitempty"`
	Text        string   `json:"text"`
	Possible    []string `json:"possible"`
	NotPossible []string `json:"notPossible"`
}

// CheckAsk reads the person key and contact column of a family's table.
func CheckAsk(t business.Table, shape string) AskCheck {
	key := personKey(t)
	contact := ""
	for i := range t.Columns {
		c := t.Columns[i]
		named := contactColumn.MatchString(c.Name) || (t.Notes != nil && contactColumn.MatchString(strings.ReplaceAll(t.Notes.Personal[c.Name], " ", "_")))
		if named && c.DistinctCount > MaxCoarse {
			contact = c.Name
			break
		}
	}
	who := cmp.Or(personWord(shape), "person")
	switch {
	case key != "" && contact != "":
		return AskCheck{Mode: AskPersonal, PersonKey: key, Contact: contact,
			Text:        fmt.Sprintf("This data names each %s by %s and holds a contact column, %s. CEAP can ask them through the Ask action, with a holdout.", who, key, contact),
			Possible:    []string{"a personal ask through the Ask action, with a holdout", "follow one " + who + " across rows"},
			NotPossible: []string{}}
	case key != "":
		return AskCheck{Mode: AskRoute, PersonKey: key,
			Text:        fmt.Sprintf("This data names each %s by %s but holds no email or phone. CEAP cannot message them. It can send the list to your system through the Route action, with a holdout.", who, key),
			Possible:    []string{"send the list of " + who + "s to your system through Route, with a holdout", "follow one " + who + " across rows"},
			NotPossible: []string{"send a personal message from CEAP"}}
	}
	text := fmt.Sprintf("This data has no %s id. CEAP cannot message or follow one %s.", who, who)
	possible := []string{"send aggregate lists to your system"}
	if shape == ShapeTrip {
		text += " It can send guidance by zone and hour to your system, and give drivers a where-to-wait list."
		possible = []string{"guidance by zone and hour sent to your system", "a where-to-wait list for drivers"}
	}
	return AskCheck{Mode: AskNone, Text: text, Possible: possible,
		NotPossible: []string{"follow one " + who, "send a personal message", "measure one " + who + "'s change"}}
}

func personWord(shape string) string {
	switch shape {
	case ShapeTrip:
		return "rider"
	case ShapeSnapshot:
		return "customer"
	case ShapeTransaction:
		return "customer"
	case ShapeLog:
		return "user"
	}
	return ""
}

// personKey is a key or id column that names a person: one with more values than a coarse grouping holds.
func personKey(t business.Table) string {
	fine := func(c dataset.ColumnProfile) bool {
		return c.DistinctCount > MaxCoarse || slices.Contains(t.Key, c.Name)
	}
	for i := range t.Columns {
		c := t.Columns[i]
		if personColumn.MatchString(c.Name) && fine(c) && !contactColumn.MatchString(c.Name) {
			return c.Name
		}
	}
	return ""
}

// BusinessAction is one thing the owner can do, made from the ranked answers of one lever under one goal: what to do,
// where, the expected effect with its strength or "effect unknown, needs a test", who can do it and the next rung.
type BusinessAction struct {
	ID         string    `json:"id"`
	Goal       string    `json:"goal"`
	Rank       int       `json:"rank"`
	Lever      string    `json:"lever"`
	Kind       string    `json:"kind"`
	Title      string    `json:"title"`
	Where      string    `json:"where"`
	Effect     string    `json:"effect"`
	Strength   string    `json:"strength,omitempty"`
	Who        string    `json:"who"`
	Next       string    `json:"next"`
	QuestionID string    `json:"questionId"`
	Evidence   []string  `json:"evidence"`
	Saw        []string  `json:"saw"`
	Score      float64   `json:"score"`
	Ask        *AskCheck `json:"ask,omitempty"`
	Guidance   *Guidance `json:"guidance,omitempty"`
	// Weak is "weak: use for ranking only" when the model the action reads scores AUC under WeakAUC.
	Weak string `json:"weak,omitempty"`
	// Peak and Warning are the model-driven plans behind the action; a person's Accept turns one into a program.
	Peak    *PeakPush      `json:"peak,omitempty"`
	Warning *RiskyMerchant `json:"warning,omitempty"`
	// PriceTest is the plan of a set_price action: its mode, who sets the price and the past evidence with its strength.
	PriceTest *PriceTestCard `json:"priceTest,omitempty"`

	anyWhere string
}

// WeakLabel is what a model under WeakAUC says on its card and in its action.
const WeakLabel = "weak: use for ranking only"

// BusinessActions turns a run's ranked answers into actions: one per lever the role or another party can pull, led by
// its best-ranked question, with every other answer of that lever as evidence, so no action shows twice. An answer
// that still needs outside data makes no action.
func BusinessActions(qs Questions, ask AskCheck) []BusinessAction {
	by := map[string]*BusinessAction{}
	var order []string
	for i := range qs.Asked {
		a := &qs.Asked[i]
		lever, ok := actionLever(qs.Shape, &a.Question)
		if !ok || staffsAPastPeriod(lever, &a.Question) || cashPlanOffGoal(qs, lever) {
			continue
		}
		b := by[lever]
		if b == nil {
			b = leadAction(qs, a, lever, ask)
			by[lever] = b
			order = append(order, lever)
		} else {
			b.Evidence = append(b.Evidence, a.Question.ID)
		}
		addAnswer(qs, b, a, lever)
	}
	out := make([]BusinessAction, 0, len(order))
	for _, l := range order {
		b := by[l]
		if b.Title == "" {
			continue
		}
		b.Where = cmp.Or(b.Where, busyWhere(qs, l), b.anyWhere)
		if l == ActPlace {
			b.Where = cmp.Or(busyWhere(qs, ActMove), b.Where)
		}
		out = append(out, *b)
	}
	slices.SortStableFunc(out, func(a, b BusinessAction) int { return cmp.Compare(b.Score, a.Score) })
	out = out[:min(MaxActions, len(out))]
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

var moneyGoal = regexp.MustCompile(`(?i)\b(money|cash|revenue|sales|spend|income|payments?)\b`)

// cashPlanOffGoal is the generic cash plan of transactions when the family's goal is not about money, such as more
// reviews or catching fraud: it would lead the actions with a finance chore that does not serve the goal.
func cashPlanOffGoal(qs Questions, lever string) bool {
	goal := first(qs.Goals)
	return lever == ActForecast && qs.Shape == ShapeTransaction && goal != "" && !moneyGoal.MatchString(goal)
}

// actionLever is the action an answer joins: its lever, or its own model action when the shape's scored rows can be
// reached. An answer no one can act on, or one that still needs outside data, joins none.
func actionLever(shape string, q *Question) (string, bool) {
	lever := leverOf(shape, q)
	if q.Method == MethodModel {
		if !modelActs(shape) {
			return "", false
		}
		lever = "model_" + q.Slots["model"]
	}
	ok := q.Actionability > 0 && lever != "" && q.Readiness != NeedsEnrichment && q.Readiness != CannotAnswer
	return lever, ok
}

// addAnswer adds one answer to its action: what CEAP saw, and an effect only a change or a test on the lever gives.
func addAnswer(qs Questions, b *BusinessAction, a *Asked, lever string) {
	q := &a.Question
	if q.Method == MethodTest {
		b.Next = testNext(qs, lever)
	}
	if b.Where == "" && whereFits(qs.Shape, lever, q) {
		b.Where = cmp.Or(slotWhere(q), a.Answer.Where)
	}
	if a.Answer.Text != "" && len(b.Saw) < 4 {
		b.Saw = append(b.Saw, a.Answer.Text)
	}
	if b.PriceTest != nil {
		b.PriceTest.addEvidence(q.ID, &a.Answer)
		b.PriceTest.addHours(q, &a.Answer)
		return
	}
	if a.Answer.Strength == StrengthEstimated && b.Strength == "" {
		b.Effect, b.Strength = "Estimated from a change: "+a.Answer.Text, StrengthEstimated
	}
	if a.Answer.Strength == StrengthProven && q.Method == MethodTest {
		b.Effect, b.Strength = "Proven by test: "+a.Answer.Text, StrengthProven
	}
}

// whereFits is whether an answer may name the action's places: "busy here now" names the places with the most rides,
// so the slowest or best-tipping places, which share its lever, do not.
func whereFits(shape, lever string, q *Question) bool {
	return shape != ShapeTrip || lever != ActMove || q.ID == "guidance_test"
}

// busyWhere is the busiest places by rides for "busy here now", read from the guidance question even when it waits for
// its neighbour table, so the action never falls back to places ranked by another metric.
func busyWhere(qs Questions, lever string) string {
	if qs.Shape != ShapeTrip || lever != ActMove {
		return ""
	}
	for i := range qs.Asked {
		if qs.Asked[i].Question.ID == "guidance_test" {
			return qs.Asked[i].Answer.Where
		}
	}
	return ""
}

// leverOf is the lever a question's answer moves, as the engine scored it.
func leverOf(_ string, q *Question) string { return q.Lever }

func leadAction(qs Questions, a *Asked, lever string, ask AskCheck) *BusinessAction {
	q := &a.Question
	b := &BusinessAction{ID: lever, Goal: cmp.Or(q.Goal, first(qs.Goals)), Lever: lever, QuestionID: q.ID, Evidence: []string{}, Saw: []string{},
		Effect: EffectUnknown, Score: q.Score, Next: "holdout test"}
	words := actionWords[qs.Shape+"/"+lever]
	if q.Method == MethodModel {
		words = modelWords(qs.Shape, q)
		b.Lever = q.Lever
		if auc := a.Answer.Numbers["auc"]; auc > 0 && auc < WeakAUC {
			b.Weak = WeakLabel
		}
	}
	b.Title, b.Kind, b.Where, b.anyWhere = words.title, words.kind, slotWhere(q), words.where
	b.Title = cmp.Or(leadTitle(lever, q), b.Title)
	b.Goal = goalFor(qs.Shape, b.Lever, b.Goal)
	b.Who = whoCan(qs, b.Lever)
	if next, ok := leverNext[b.Lever]; ok {
		b.Next = next
	}
	if q.Method == MethodTest {
		b.Next = testNext(qs, lever)
	}
	if q.Method == MethodModel {
		b.Next = "holdout test of the model's top-ranked rows against a held-out share"
	}
	if lever == ActMove && qs.Shape == ShapeTrip && qs.Guidance != nil {
		g := qs.Guidance
		b.Kind, b.Guidance = KindGuidance, g
		b.Where = fmt.Sprintf("%s, %d treated zones, %d held out", g.Hours, len(g.Pairs), len(g.Pairs))
		b.Next = testNext(qs, lever)
	}
	if b.Kind == KindPriceTest {
		b.Effect, b.Next, b.PriceTest = program.EffectUntilRead, "a price test with matched zone pairs, after a person's Accept", priceTestCard(qs)
	}
	if b.Kind == KindAsk || b.Kind == KindRoute && (lever == ActKeep || lever == ActOffer) {
		b.Kind, b.Ask = askKind(ask), &ask
	}
	return b
}

// leverNext is the next rung of a lever a holdout test cannot measure: a watch alerts on new runs, a fix and a plan
// are read against the next data.
var leverNext = map[string]string{
	ActWatch:    "an alert when a level's share leaves its usual range on the next log runs",
	ActFix:      "a fix, then the same count on the next log runs",
	ActForecast: "the plan against the next data version",
}

// pastPeriod names a dimension that never comes back, such as one month or one simulation day.
var pastPeriod = regexp.MustCompile(`(?i)^(month|day|date|week|year|step)s?$`)

// staffsAPastPeriod says whether an answer would staff reviews for one past period, such as 1997-02 or day 2 of a
// simulation: staff plans for hours and weekdays, which come back, not for a period that is over.
func staffsAPastPeriod(lever string, q *Question) bool {
	return lever == ActReview && pastPeriod.MatchString(q.Slots["dimension"])
}

// goalFor is the goal a plan serves: its own goal when the goal's role plans, else the goal of the role that does, so
// a cash plan never sits under the goal of catching risky transactions.
func goalFor(shape, lever, goal string) string {
	if lever != ActForecast {
		return goal
	}
	roles := shapeRoles[shape]
	if i := slices.IndexFunc(roles, func(r Role) bool { return r.Goal == goal }); i < 0 || slices.Contains(roles[i].Acts, lever) {
		return goal
	}
	if i := slices.IndexFunc(roles, func(r Role) bool { return slices.Contains(r.Acts, lever) }); i >= 0 {
		return roles[i].Goal
	}
	return goal
}

// testNext is the next rung of an action whose lever only a test answers.
func testNext(qs Questions, lever string) string {
	how := "holdout test"
	if lever == ActMove && qs.Shape == ShapeTrip {
		how = "holdout test with matched zone pairs"
	}
	return how + ": " + strings.ToLower(TestNeedsData[:1]) + TestNeedsData[1:]
}

func askKind(ask AskCheck) string {
	if ask.Mode == AskPersonal {
		return KindAsk
	}
	return KindRoute
}

func first(s []string) string {
	if len(s) == 0 {
		return ""
	}
	return s[0]
}

// roleWho names a role as a person; a role stored as a department name, such as "Finance", reads as its team.
func roleWho(name string) string {
	if lower(name) == "finance" {
		return "finance team"
	}
	return lower(name)
}

// whoCan names who pulls a lever: the run's role when it holds it, else the shape's role that does.
func whoCan(qs Questions, lever string) string {
	for _, r := range qs.Roles {
		if r.ID == qs.Role && slices.Contains(r.Acts, lever) {
			return "you, the " + roleWho(r.Name)
		}
	}
	for _, r := range qs.Roles {
		if slices.Contains(r.Acts, lever) {
			return askOther(roleWho(r.Name), lever)
		}
	}
	return "nobody can change this from the data"
}

// leverVerbs say what another role does with an action, so the who-line reads as a step the owner can take.
var leverVerbs = map[string]string{ActPlace: "share it with drivers", ActSetPrice: "change the fee", ActForecast: "plan with it", ActBlock: "hold the payments"}

// askOther is the who-line of an action another role pulls, such as "ask your fleet owner to share it with drivers".
func askOther(role, lever string) string {
	whose := "your " + role
	if role == "regulator" {
		whose = "the regulator"
	}
	verb, ok := leverVerbs[lever]
	if !ok {
		verb = "act on it"
	}
	return "ask " + whose + " to " + verb
}

// leadTitle is an action title that names what its lead question ranks by, when the shape's title would name another.
func leadTitle(lever string, q *Question) string {
	dim := q.Slots["dimension"]
	switch {
	case q.Method == MethodModel || dim == "":
		return ""
	case lever == ActReview:
		return fmt.Sprintf("Staff reviews for the %ss with the highest %s rate", dim, q.Slots["outcome"])
	case lever == ActForecast && q.ID == "amount_band":
		return "Plan cash by the amount band that moves the most money"
	case lever == ActFix && q.Slots["level"] != "":
		return fmt.Sprintf("Open a fix for the %s lines that gather at one %s", q.Slots["level"], dim)
	}
	return ""
}

func slotWhere(q *Question) string {
	if h := q.Slots["hours"]; h != "" {
		return "weekday " + h
	}
	return ""
}

type actionText struct{ title, kind, where string }

// modelActs is whether a shape's scored rows can be reached: a trip or log row is past and names nobody to act on.
func modelActs(shape string) bool { return shape == ShapeTransaction || shape == ShapeSnapshot }

func modelWords(shape string, q *Question) actionText {
	name := cmp.Or(q.Slots["title"], q.Slots["model"])
	if shape == ShapeSnapshot {
		return actionText{fmt.Sprintf("Reach the customers the %s model ranks highest, with a holdout", name), KindRoute, "the top scores, within the alert budget"}
	}
	return actionText{fmt.Sprintf("Review the transactions the %s model ranks highest, within the daily alert budget", name), KindReview, "the top scores, within the alert budget"}
}

// ModelAction is what one model's scores feed: the business action that reads them, or why none does.
type ModelAction struct {
	Model   string `json:"model"`
	FeedsID string `json:"feedsId,omitempty"`
	Feeds   string `json:"feeds,omitempty"`
	Text    string `json:"text"`
	Weak    string `json:"weak,omitempty"`
}

// ModelActions links each model the run asked to the action that uses its scores, or says "no action uses these
// scores" with the reason.
func ModelActions(qs Questions, acts []BusinessAction, ask AskCheck) map[string]ModelAction {
	out := map[string]ModelAction{}
	for i := range qs.Asked {
		q, a := &qs.Asked[i].Question, &qs.Asked[i].Answer
		if q.Method != MethodModel {
			continue
		}
		name := q.Slots["model"]
		m := ModelAction{Model: cmp.Or(q.Slots["title"], name)}
		if auc := a.Numbers["auc"]; auc > 0 && auc < WeakAUC {
			m.Weak = WeakLabel
		}
		for j := range acts {
			if acts[j].QuestionID == q.ID {
				m.FeedsID, m.Feeds = acts[j].ID, acts[j].Title
				m.Text = fmt.Sprintf("Feeds the business action %q, %d of %d.", acts[j].Title, acts[j].Rank, len(acts))
			}
		}
		if m.Text == "" {
			m.Text = "No action uses these scores: " + noModelAction(qs.Shape, ask)
		}
		out[name] = m
	}
	return out
}

func noModelAction(shape string, ask AskCheck) string {
	switch {
	case shape == ShapeTrip:
		return "this data has no rider id, so a scored ride reaches nobody, and the business actions here work by zone and hour."
	case shape == ShapeLog:
		return "a scored log line is past, and the business actions here work by level and hour."
	case ask.Mode == AskNone:
		return "this data has no person key, so no action can reach one scored row."
	}
	return "the model's question ranks below the actions CEAP shows, so none reads its scores yet."
}

var actionWords = map[string]actionText{
	ShapeTrip + "/" + ActMove:     {"Send \"busy here now\" by zone and hour to dispatch", KindGuidance, "the busiest zones in weekday daytime hours"},
	ShapeTrip + "/" + ActSetPrice: {"Send the price setter a peak-hour price test", KindPriceTest, "the weekday hours the answers name"},
	ShapeTrip + "/" + ActPlace:    {"Give drivers a where-to-wait list of the zones that hold the weekday rides", KindRoute, "the zones the answers name"},
	ShapeSnapshot + "/" + ActKeep: {"Reach the customers in the highest-rate segment with a retention offer", KindRoute, "the segment the answer names"},
	ShapeSnapshot + "/" + ActOffer: {"Offer a longer contract to the segment and tenure band that hold the most customers with the outcome", KindRoute,
		"the segment and tenure band the answer names"},
	ShapeSnapshot + "/" + ActForecast:    {"Plan for the monthly revenue at risk", KindPlan, "the revenue the answer names"},
	ShapeTransaction + "/" + ActBlock:    {"Review the riskiest transactions first, within a daily alert budget", KindReview, "the rows the answers rank highest"},
	ShapeTransaction + "/" + ActReview:   {"Staff reviews for the hours with the highest outcome rate", KindReview, "the hours the answer names"},
	ShapeTransaction + "/" + ActForecast: {"Plan cash by the type that moves the most money", KindPlan, "the types the answer names"},
	ShapeLog + "/" + ActFix:              {"Open a fix for the noisiest error level and hour", KindRoute, "the levels the answer names"},
	ShapeLog + "/" + ActWatch:            {"Watch the share of each log level and alert when the rarest level grows", KindRoute, "every log line, by level"},
}

// PriceTestCard is a price test as its action shows it: the mode, who sets the price, the past evidence with its
// strength label and "Effect unknown until the test reads it." A letter goes to the price setter; a route test goes to
// the owner's pricing route and needs a fee policy.
type PriceTestCard struct {
	Mode     string             `json:"mode"`
	Setter   string             `json:"setter"`
	Practice string             `json:"practice,omitempty"`
	Change   string             `json:"change,omitempty"`
	Hours    []int              `json:"hours,omitempty"`
	Evidence []program.Evidence `json:"evidence"`
	Effect   string             `json:"effect"`
}

// priceTestCard is a route test when the run's role sets prices, else a letter to the role that does.
func priceTestCard(qs Questions) *PriceTestCard {
	c := &PriceTestCard{Mode: program.PriceTestLetter, Setter: "the price setter", Evidence: []program.Evidence{}, Effect: program.EffectUntilRead}
	for _, r := range qs.Roles {
		switch {
		case r.ID == qs.Role && slices.Contains(r.Acts, ActSetPrice):
			c.Mode, c.Setter = program.PriceTestRoute, "you, the "+roleWho(r.Name)
			return c
		case slices.Contains(r.Acts, ActSetPrice) && c.Setter == "the price setter":
			c.Setter = "the " + roleWho(r.Name)
		}
	}
	return c
}

// addEvidence quotes an answer as past evidence with its strength; an answer with no strength label is not evidence.
func (c *PriceTestCard) addEvidence(id string, a *Answer) {
	if a.Text == "" || program.StrengthWords[a.Strength] == "" {
		return
	}
	c.Evidence = append(c.Evidence, program.Evidence{ID: id, Text: a.Text, Strength: a.Strength})
}

// MaxSuggests is how many actions the brief's Suggests section shows.
const MaxSuggests = 3

// Suggestion is one action the brief may suggest with its rank inputs: the people or rides it can reach and whether it
// is a practice not checked on the owner's data.
type Suggestion struct {
	Action     BusinessAction
	Reach      float64
	NotChecked bool
}

var strengthOrder = map[string]int{StrengthObserved: 1, StrengthEstimated: 2, StrengthProven: 3}

// RankSuggests orders the suggestions by who can act (the owner's role first), then evidence strength, then expected
// reach, and keeps at most MaxSuggests. A practice not checked on the owner's data ranks below every action the data
// backs.
func RankSuggests(in []Suggestion) []BusinessAction {
	list := slices.Clone(in)
	slices.SortStableFunc(list, func(a, b Suggestion) int {
		return cmp.Or(compareTrue(!a.NotChecked, !b.NotChecked), compareTrue(ownerActs(a.Action), ownerActs(b.Action)),
			cmp.Compare(evidenceStrength(b.Action), evidenceStrength(a.Action)), cmp.Compare(b.Reach, a.Reach))
	})
	out := make([]BusinessAction, 0, min(MaxSuggests, len(list)))
	for i := range list[:min(MaxSuggests, len(list))] {
		a := list[i].Action
		a.Rank = i + 1
		out = append(out, a)
	}
	return out
}

// compareTrue puts true before false.
func compareTrue(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

func ownerActs(a BusinessAction) bool { return strings.HasPrefix(a.Who, "you") }

// evidenceStrength is the action's own strength, or for a price test the strongest of its past evidence.
func evidenceStrength(a BusinessAction) int {
	best := strengthOrder[a.Strength]
	if a.PriceTest != nil {
		for _, e := range a.PriceTest.Evidence {
			best = max(best, strengthOrder[e.Strength])
		}
	}
	return best
}

// addHours takes the hours and the change to test from the peak fee question: the weekday block where the charge is.
func (c *PriceTestCard) addHours(q *Question, a *Answer) {
	from, okFrom := a.Numbers["from_hour"]
	to, okTo := a.Numbers["to_hour"]
	if len(c.Hours) > 0 || !okFrom || !okTo || from > to || from < 0 || to > 23 {
		return
	}
	for h := int(from); h <= int(to); h++ {
		c.Hours = append(c.Hours, h)
	}
	c.Change = "a peak-hour price on weekday rides " + q.Slots["hours"]
}
