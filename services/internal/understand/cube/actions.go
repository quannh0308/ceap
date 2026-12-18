package cube

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

const (
	AskPersonal = "ask"
	AskRoute    = "route"
	AskNone     = "none"

	KindGuidance = "guidance"
	KindRoute    = "route"
	KindAsk      = "ask"
	KindReview   = "review"
	KindPlan     = "plan"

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
		if contactColumn.MatchString(c.Name) || (t.Notes != nil && contactColumn.MatchString(strings.ReplaceAll(t.Notes.Personal[c.Name], " ", "_"))) {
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
}

// BusinessActions turns a run's ranked answers into actions: one per lever the role or another party can pull, led by
// its best-ranked question, with every other answer of that lever as evidence, so no action shows twice. An answer
// that still needs outside data makes no action.
func BusinessActions(qs Questions, ask AskCheck) []BusinessAction {
	by := map[string]*BusinessAction{}
	var order []string
	for i := range qs.Asked {
		a := &qs.Asked[i]
		q := &a.Question
		lever := leverOf(qs.Shape, q)
		if q.Actionability <= 0 || lever == "" || q.Readiness == NeedsEnrichment || q.Readiness == CannotAnswer {
			continue
		}
		b := by[lever]
		if b == nil {
			b = leadAction(qs, a, lever, ask)
			by[lever] = b
			order = append(order, lever)
		} else {
			b.Evidence = append(b.Evidence, q.ID)
		}
		if q.Method == MethodTest {
			b.Next = testNext(qs, lever)
		}
		if a.Answer.Text != "" && len(b.Saw) < 4 {
			b.Saw = append(b.Saw, a.Answer.Text)
		}
		if a.Answer.Strength == StrengthEstimated && b.Strength == "" {
			b.Effect, b.Strength = "Estimated from a change: "+a.Answer.Text, StrengthEstimated
		}
		if a.Answer.Strength == StrengthProven && q.Method == MethodTest {
			b.Effect, b.Strength = "Proven by test: "+a.Answer.Text, StrengthProven
		}
	}
	out := make([]BusinessAction, 0, len(order))
	for _, l := range order {
		out = append(out, *by[l])
	}
	slices.SortStableFunc(out, func(a, b BusinessAction) int { return cmp.Compare(b.Score, a.Score) })
	out = out[:min(MaxActions, len(out))]
	for i := range out {
		out[i].Rank = i + 1
	}
	return out
}

// leverOf is the lever a question's answer moves, as the engine scored it.
func leverOf(_ string, q *Question) string { return q.Lever }

func leadAction(qs Questions, a *Asked, lever string, ask AskCheck) *BusinessAction {
	q := &a.Question
	b := &BusinessAction{ID: lever, Goal: cmp.Or(q.Goal, first(qs.Goals)), Lever: lever, QuestionID: q.ID, Evidence: []string{}, Saw: []string{},
		Effect: EffectUnknown, Score: q.Score, Who: whoCan(qs, lever), Next: "holdout test"}
	words := actionWords[qs.Shape+"/"+lever]
	b.Title, b.Kind, b.Where = words.title, words.kind, cmp.Or(slotWhere(q), words.where)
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
	if b.Kind == KindAsk || b.Kind == KindRoute && (lever == ActKeep || lever == ActOffer) {
		b.Kind, b.Ask = askKind(ask), &ask
	}
	return b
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

// whoCan names who pulls a lever: the run's role when it holds it, else the shape's role that does.
func whoCan(qs Questions, lever string) string {
	for _, r := range qs.Roles {
		if r.ID == qs.Role && slices.Contains(r.Acts, lever) {
			return "you, the " + lower(r.Name)
		}
	}
	for _, r := range qs.Roles {
		if slices.Contains(r.Acts, lever) {
			return "the " + lower(r.Name) + "; you can ask them"
		}
	}
	return "nobody can change this from the data"
}

func slotWhere(q *Question) string {
	if h := q.Slots["hours"]; h != "" {
		return "weekday " + h
	}
	return ""
}

type actionText struct{ title, kind, where string }

var actionWords = map[string]actionText{
	ShapeTrip + "/" + ActMove:     {"Send \"busy here now\" guidance by zone and hour to your dispatch system", KindGuidance, "the busiest zones in weekday daytime hours"},
	ShapeTrip + "/" + ActSetPrice: {"Ask the regulator to test a peak-hour fee", KindRoute, "the weekday hours the answers name"},
	ShapeTrip + "/" + ActPlace:    {"Give drivers a where-to-wait list of the zones that hold the weekday rides", KindRoute, "the zones the answers name"},
	ShapeSnapshot + "/" + ActKeep: {"Reach the customers in the highest-rate segment with a retention offer", KindRoute, "the segment the answer names"},
	ShapeSnapshot + "/" + ActOffer: {"Offer a longer contract to the segment and tenure band that hold the most customers with the outcome", KindRoute,
		"the segment and tenure band the answer names"},
	ShapeSnapshot + "/" + ActForecast:    {"Plan for the monthly revenue at risk", KindPlan, "the revenue the answer names"},
	ShapeTransaction + "/" + ActBlock:    {"Review the riskiest transactions first, within a daily alert budget", KindReview, "the rows the answers rank highest"},
	ShapeTransaction + "/" + ActReview:   {"Staff reviews for the hours with the highest outcome rate", KindReview, "the hours the answer names"},
	ShapeTransaction + "/" + ActForecast: {"Plan cash by the type that moves the most money", KindPlan, "the types the answer names"},
	ShapeLog + "/" + ActFix:              {"Open a fix for the noisiest error level and hour", KindRoute, "the levels the answer names"},
}
