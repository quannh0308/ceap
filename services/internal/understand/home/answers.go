package home

import (
	"fmt"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	MaxStandsOut  = 3
	KindOutlier   = "outlier"
	SmallSample   = 500
	ActionFraud   = "install-fraud-check"
	FraudApp      = "fraud-check"
	fraudTemplate = "fraud"
)

// Pages says which family pages apply: both are shop pages, so Products needs the shop pack and an item column, Customers the shop pack and a person column.
type Pages struct {
	Products, Customers bool
}

func FindPages(f Family) Pages {
	tags := f.Tags
	if len(tags) == 0 {
		for _, t := range f.Group.Tables {
			tags = append(tags, business.RuleRoles(t, f.Group.Packs...)...)
		}
	}
	has := func(role string) bool {
		return slices.ContainsFunc(tags, func(t business.RoleTag) bool { return t.Role == role })
	}
	shop := f.ShopActive()
	return Pages{Products: shop && has("item"), Customers: shop && has("person")}
}

// Answers states each outcome template of the active packs on the family's tables.
func Answers(f Family) []packs.Answer {
	var tables []packs.TableFacts
	for _, t := range f.Group.Tables {
		tf := packs.TableFacts{Dataset: t.Dataset, Rows: t.Rows}
		for _, tag := range business.PackRoles(t, f.Group.Packs) {
			c, _ := t.Column(tag.Column)
			tf.Columns = append(tf.Columns, packs.Column{Name: tag.Column, Role: tag.PackRole, Distinct: c.DistinctCount})
		}
		tables = append(tables, tf)
	}
	out := packs.Outcomes(f.Group.Packs, tables)
	for i := range out {
		if a := &out[i]; a.State == packs.StateCanLearn && a.Flag != "" {
			if label, ok := describeLabel(f.Table(a.Dataset), a.Flag, a.Entity); ok {
				a.Reason = label + ". " + appNote(a.App)
			}
		}
	}
	return out
}

// ShownAnswers are the outcome templates that fit what the family's rows are: a template that waits on data names one
// of the family's own nouns, so card payments are not asked for a loan table; a fraud template the family's own fraud
// label answers reads as that label, learned once a person accepts it.
func ShownAnswers(f Family, answers []packs.Answer) []packs.Answer {
	nouns := map[string]bool{}
	for _, n := range f.Nouns {
		nouns[n] = true
	}
	var out []packs.Answer
	for i := range answers {
		a := &answers[i]
		if a.State != packs.StateMissing || nouns[a.Entity] {
			out = append(out, *a)
			continue
		}
		if a.Name != fraudTemplate {
			continue
		}
		if l, ok := fraudLabel(f); ok {
			noun := f.Noun(l.Dataset)
			out = append(out, packs.Answer{Pack: a.Pack, Name: a.Name, Label: "The " + noun + " is fraud", Entity: noun, State: packs.StateCanLearn,
				Dataset: l.Dataset, Flag: l.Column, Reason: DescribeLabel(f, l) + ". CEAP learns it from this column once a person accepts it",
				Next: "Accept \"" + LabelTitle(f, l) + "\" under Actions"})
		}
	}
	return out
}

func fraudLabel(f Family) (business.Label, bool) {
	for i := range f.Labels {
		if strings.Contains(packs.Plain(f.Labels[i].Column), "fraud") {
			return f.Labels[i], true
		}
	}
	return business.Label{}, false
}

func describeLabel(t business.Table, flag, entity string) (string, bool) {
	n, ok := countPositives(t, flag)
	if !ok || t.Rows == 0 {
		return "", false
	}
	return fmt.Sprintf("%s of %s %ss are fraud (%.1f%%)", formatCount(n), formatCount(t.Rows), entity, 100*float64(n)/float64(t.Rows)), true
}

// appNote says who learns an outcome an app learns: the app, with its own model, and only once it is installed; CEAP's
// own models never learn it.
func appNote(app string) string {
	return "The " + packs.AppTitle(app) + " app learns this outcome with its own model and holds the risky payments, once installed; it is not installed, so nothing learns it now"
}

func installedNote(app string) string {
	return "The " + packs.AppTitle(app) + " app learns this outcome with its own model and holds the risky payments"
}

// MarkInstalled words the app note of each answer whose app is installed as the app holding the payments now.
func MarkInstalled(answers []packs.Answer, installed []string) {
	for i := range answers {
		if a := &answers[i]; a.App != "" && slices.Contains(installed, a.App) {
			a.Reason = strings.Replace(a.Reason, appNote(a.App), installedNote(a.App), 1)
		}
	}
}

// FirstModelWords is the state of a label's capped first model in the words the Learned card, the Actions page and
// the Models page share, or "" when none ran.
func FirstModelWords(state string) string {
	switch state {
	case "failed":
		return "Not in use: CEAP's capped first model did not pass its checks."
	case "passed":
		return "Passed its first run; it waits for a person to accept it."
	case "running":
		return "CEAP is learning a capped first model now."
	}
	return ""
}

// MarkStopped words the app note of each answer whose outcome model failed its checks, with no champion kept: no
// model learns it now and no app holds a payment by it.
func MarkStopped(answers []packs.Answer, failed map[string]string) {
	for i := range answers {
		a := &answers[i]
		if _, ok := failed["label-"+a.Dataset+"-"+a.Flag]; !ok || a.App == "" {
			continue
		}
		stopped := "CEAP's model of this outcome failed its checks, so no score is used and the " + packs.AppTitle(a.App) + " app holds no payment by it yet"
		a.Reason = strings.Replace(a.Reason, appNote(a.App), stopped, 1)
		a.Reason = strings.Replace(a.Reason, installedNote(a.App), stopped, 1)
	}
}

// pickStandsOut keeps the top facts that are findings; an outlier is a data error and goes to Quality.
func pickStandsOut(questions []business.Fact) (stands, outliers []business.Fact) {
	for i := range questions {
		switch {
		case questions[i].Kind == KindOutlier:
			outliers = append(outliers, questions[i])
		case len(stands) < MaxStandsOut:
			stands = append(stands, questions[i])
		}
	}
	return stands, outliers
}

func fraudAction(x Facts) (Action, bool) {
	i := slices.IndexFunc(x.Answers, func(a packs.Answer) bool { return a.Name == fraudTemplate && a.State == packs.StateCanLearn })
	if i < 0 || slices.Contains(x.Installed, FraudApp) {
		return Action{}, false
	}
	ans := x.Answers[i]
	t := x.Family.Table(ans.Dataset)
	a := Action{ID: ActionFraud, Kind: KindProgram, By: ByCEAP, Title: "Hold risky payments: install Fraud check",
		Count: t.Rows, Unit: "transactions", Dataset: ans.Dataset, Column: ans.Flag, Link: "/apps/" + FraudApp, State: StateSuggested}
	if _, ok := x.Failed["label-"+ans.Dataset+"-"+ans.Flag]; ok {
		a.State, a.Blocked = StateBlocked, "Stopped: the fraud model failed its checks, so the app would have no score to hold payments by"
	}
	parts := []string{ans.Reason + "."}
	if fact, ok := findFlagFact(x.Questions, ans.Flag); ok {
		if strings.Contains(fact.Finding, "cash withdrawal") {
			a.Title = "Hold risky cash withdrawals: install Fraud check"
		}
		parts = append(parts, strings.TrimSuffix(fact.Finding, ".")+".")
	}
	if n, ok := countPositives(t, ans.Flag); ok && n < SmallSample {
		parts = append(parts, fmt.Sprintf("Small sample: %s fraud rows, under %d examples, so the first model is a rough guide.", formatCount(n), SmallSample))
	}
	a.Why = strings.Join(parts, " ")
	return a, true
}

func findFlagFact(questions []business.Fact, flag string) (business.Fact, bool) {
	i := slices.IndexFunc(questions, func(q business.Fact) bool { return slices.Contains(q.Columns, flag) })
	if i < 0 {
		return business.Fact{}, false
	}
	return questions[i], true
}

// CountLabels counts a 0/1 flag's positives and all examples in a table, from its profile.
func CountLabels(t business.Table, flag string) (positives, examples int64, ok bool) {
	n, ok := countPositives(t, flag)
	return n, t.Rows, ok
}

func countPositives(t business.Table, flag string) (int64, bool) {
	c, ok := t.Column(flag)
	if !ok || c.Mean == nil {
		return 0, false
	}
	return int64(*c.Mean*float64(t.Rows) + 0.5), true
}
