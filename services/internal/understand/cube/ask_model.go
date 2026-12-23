package cube

import (
	"fmt"
	"math"
	"strings"
)

const (
	// WeakAUC is the AUC under which a model may rank rows but should drive no automatic action.
	WeakAUC = 0.65
	// SkillAUC is the AUC gain over chance at which the model rung gets its full confidence.
	SkillAUC   = 0.25
	maxDrivers = 3
)

// Model is a passing outcome model of the family that the model rung reads: what it predicts, how well it ranks on
// held-out rows and what goes with a high score.
type Model struct {
	Name      string   `json:"name"`
	Title     string   `json:"title,omitempty"`
	Predicts  string   `json:"predicts"`
	Entity    string   `json:"entity"`
	AUC       float64  `json:"auc"`
	RuleAUC   float64  `json:"ruleAuc"`
	TestRows  int64    `json:"testRows"`
	Examples  int64    `json:"examples"`
	Positives int64    `json:"positives"`
	Drivers   []string `json:"drivers"`
	Limits    []string `json:"limits,omitempty"`
}

// modelLever is what a role does with a ranking of the shape's rows.
var modelLever = map[string]string{ShapeTrip: ActMove, ShapeSnapshot: ActKeep, ShapeTransaction: ActReview, ShapeLog: ActWatch}

// skill scales the model rung's confidence by how far the model's AUC is above chance: 0 at 0.5, 1 at 0.75 or more.
func skill(auc float64) float64 { return math.Min(1, math.Max(0, (auc-0.5)/SkillAUC)) }

// models asks one question per passing model: which rows it ranks as most likely to have its outcome, and how well.
func (g grammar) models(ms []Model) []found {
	out := make([]found, 0, len(ms))
	for i := range ms {
		if f, ok := g.model(&ms[i]); ok {
			out = append(out, f)
		}
	}
	return out
}

func (g grammar) model(m *Model) (found, bool) {
	if m.AUC <= 0 || m.TestRows <= 0 {
		return found{}, false
	}
	n := newNumbers()
	for _, tok := range groundNumber.FindAllString(m.Predicts, -1) {
		v := mustFloat(strings.ReplaceAll(tok, ",", ""))
		digits := 0
		if _, frac, ok := strings.Cut(tok, "."); ok {
			digits = len(frac)
		}
		n.put("predicts_"+tok, v, digits)
	}
	entity, title := cmpText(m.Entity, "row"), ModelTitle(m)
	q := Question{ID: "model_" + m.Name, Text: fmt.Sprintf("Which %ss does the %s model rank highest for %q?", entity, title, m.Predicts), Template: "model.rank",
		Slots: map[string]string{"model": m.Name, "title": title, "outcome": m.Predicts}, Metric: "chance of " + m.Predicts, Formula: "the " + title + " model's score, judged by AUC on held-out rows",
		Columns: m.Drivers, Method: MethodModel, Readiness: ReadyNow}
	n.put("auc", m.AUC, 2)
	n.put("rule_auc", m.RuleAUC, 2)
	n.put("pairs_of", 100, 0)
	text := fmt.Sprintf("The %s model ranks %ss by the chance that %s. On %s held-out %ss it puts %s of 100 pairs the right way round, against %s for the best one-column rule.",
		title, entity, m.Predicts, fmtN(n.put("test_rows", float64(m.TestRows), 0), 0), entity, fmtN(n.put("auc_pairs", math.Round(100*m.AUC), 0), 0), fmtN(n.put("rule_pairs", math.Round(100*m.RuleAUC), 0), 0))
	if len(m.Drivers) > 0 {
		text += fmt.Sprintf(" What goes with a high score: %s.", strings.Join(m.Drivers[:min(maxDrivers, len(m.Drivers))], ", "))
	}
	limits := []string{"A model shows what goes with the outcome. It does not say what a change would do: that needs a test."}
	if m.AUC < WeakAUC {
		n.put("weak_auc", WeakAUC, 2)
		limits = append(limits, fmt.Sprintf("Weak: it puts under %s of 100 pairs the right way round, so use it for ranking only.", fmtN(n.put("weak_pairs", math.Round(100*WeakAUC), 0), 0)))
	}
	limits = append(limits, m.Limits...)
	a := Answer{Strength: StrengthObserved, Numbers: n, Text: text, Limits: limits}
	share := float64(m.Examples) / max(g.rows, 1)
	f := found{q: q, a: a, lever: modelLever[g.p.Shape], support: float64(m.TestRows), share: share, auc: m.AUC,
		what: fmt.Sprintf("%s of rows, the %ss the model scores", pct(math.Min(1, share)), entity)}
	return f, true
}

// ModelTitle is a model's plain name: a model CEAP learned from a label column, "label-<dataset>-<column>", reads as
// the column's outcome, so label-paysim_full-is_fraud reads "fraud".
func ModelTitle(m *Model) string {
	if m.Title != "" {
		return m.Title
	}
	if parts := strings.SplitN(m.Name, "-", 3); len(parts) == 3 && parts[0] == "label" {
		return outcomeWords(parts[2])
	}
	return m.Name
}

func cmpText(s, or string) string {
	if s == "" {
		return or
	}
	return s
}
