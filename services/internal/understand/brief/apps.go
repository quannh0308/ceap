package brief

import (
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/brain"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	ActApp = "app"

	NoLearner = "neither CEAP's own models nor an app learn this label on this data yet"
)

var shopReasons = []string{NoOrderKey, "CEAP's models learn order outcomes, and this family has no orders table with an order time"}

// AppReason says that an app, not CEAP's own models, learns a pack outcome.
func AppReason(a packs.Answer) string {
	return "CEAP's own models do not learn " + strings.ReplaceAll(a.Name, "-", " ") + "; the " + packs.AppTitle(a.App) + " app does, so act on this goal through that app"
}

// LinkApps points each goal on a flag an app learns at that app, and drops shop wording from goals on data with no orders.
func LinkApps(f home.Family, goals []Goal) []Goal {
	answers := appAnswers(f)
	orders := brain.PlanOutcomes(f).Orders != nil
	out := slices.Clone(goals)
	for i := range out {
		o := &out[i].Outcome
		if o.State != OutcomeCannotLearn && o.State != OutcomeFailed {
			continue
		}
		if a, ok := answerFor(answers, out[i].Columns); ok {
			out[i].Act, o.State, o.Reason, o.App = ActApp, OutcomeCannotLearn, AppReason(a), a.App
			continue
		}
		if !orders && slices.Contains(shopReasons, o.Reason) {
			o.Reason = NoLearner
		}
	}
	return out
}

// LinkRead applies LinkApps to a read brief and rewrites the checks of the goal claims it changed.
func LinkRead(f home.Family, r Read) Read {
	r.Goals = LinkApps(f, r.Goals)
	r.Claims = slices.Clone(r.Claims)
	for n := range r.Goals {
		g := &r.Goals[n]
		for i := range r.Claims {
			if c := &r.Claims[i]; c.Kind == KindGoal && slices.Contains(g.Claims, c.ID) && c.Check.Template == TemplateOutcome {
				c.Check = goalCheck(g.Outcome)
			}
		}
	}
	return r
}

func appAnswers(f home.Family) []packs.Answer {
	var out []packs.Answer
	answers := home.Answers(f)
	for i := range answers {
		if a := &answers[i]; a.State == packs.StateCanLearn && a.App != "" && a.Flag != "" {
			out = append(out, *a)
		}
	}
	return out
}

func answerFor(answers []packs.Answer, cols []string) (packs.Answer, bool) {
	i := slices.IndexFunc(answers, func(a packs.Answer) bool { return slices.Contains(cols, a.Flag) })
	if i < 0 {
		return packs.Answer{}, false
	}
	return answers[i], true
}

func servesApp(g Goal, a *home.Action) bool {
	return g.Outcome.App != "" && a.Kind == home.KindProgram && a.Link == "/apps/"+g.Outcome.App
}
