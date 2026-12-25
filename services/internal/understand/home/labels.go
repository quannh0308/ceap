package home

import (
	"fmt"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

// KindOutcome is the suggested action to learn a label column; nothing learns until a person accepts it.
const KindOutcome = "outcome"

// labelWords say what a positive row is, by the outcome word in the column name.
var labelWords = []struct{ name, word string }{
	{"chargeback", "charged back"}, {"fraud", "fraud"}, {"default", "in default"}, {"churn", "churned"},
	{"cancel", "cancelled"}, {"return", "returned"}, {"fail", "failed"},
}

// LabelTitle is the plain label of a label column, such as "Learn which card payments are fraud".
func LabelTitle(f Family, l business.Label) string {
	return fmt.Sprintf("Learn which %s are %s", Plural(f.Noun(l.Dataset)), labelWord(l.Column))
}

// LabelPredicts says what the label's model predicts, such as "the card payment is fraud".
func LabelPredicts(f Family, l business.Label) string {
	return fmt.Sprintf("the %s is %s", f.Noun(l.Dataset), labelWord(l.Column))
}

func labelWord(column string) string {
	plain := packs.Plain(column)
	for _, w := range labelWords {
		if strings.Contains(plain, w.name) {
			return w.word
		}
	}
	return "marked by " + words(column)
}

// DescribeLabel says how many rows a label marks, such as "is_fraud marks 105,740 of 24,937,300 card payments (0.42%)".
func DescribeLabel(f Family, l business.Label) string {
	return fmt.Sprintf("%s marks %s of %s (%s)", l.Column, formatCount(l.Positives), CountOf(l.Rows, f.Noun(l.Dataset)), labelShare(l.Share()))
}

func labelShare(share float64) string {
	if share < 0.01 {
		return fmt.Sprintf("%.2f%%", 100*share)
	}
	return fmt.Sprintf("%.1f%%", 100*share)
}

// RefusedWords says why CEAP refused to learn an outcome in a short state, such as "Refused: too few positives".
func RefusedWords(reason string) string {
	if strings.Contains(reason, "positives") {
		return "Refused: too few positives"
	}
	return "Refused: " + reason
}

// labelActions suggest learning each label column, with its rule baseline and the columns refused as features.
func labelActions(x Facts) []Action {
	f := x.Family
	var out []Action
	for i := range f.Labels {
		l := f.Labels[i]
		a := Action{ID: "learn-" + l.Dataset + "-" + l.Column, Kind: KindOutcome, By: ByCEAP, Title: LabelTitle(f, l),
			Count: l.Positives, Unit: Plural(f.Noun(l.Dataset)), Dataset: l.Dataset, Column: l.Column, State: StateSuggested,
			Link: "/data/" + f.ID + "/brain", Label: &l, Entity: f.Noun(l.Dataset)}
		parts := []string{DescribeLabel(f, l) + "."}
		if l.Rule != "" {
			parts = append(parts, fmt.Sprintf("%s is the source's own rule flag; CEAP judges a model against it.", l.Rule))
		}
		if n := len(l.Leakage); n > 0 {
			parts = append(parts, fmt.Sprintf("%d columns that give the label away are left out of the features.", n))
		}
		if len(l.Others) > 0 {
			parts = append(parts, "Other label columns to choose from: "+strings.Join(l.Others, ", ")+".")
		}
		parts = append(parts, "Nothing learns until a person accepts it.")
		if words := FirstModelWords(x.First["label-"+l.Dataset+"-"+l.Column]); words != "" {
			parts[len(parts)-1] = words + " A full run waits for a person to accept it."
		}
		parts[len(parts)-1] = markLabelState(x, &l, &a, parts[len(parts)-1])
		a.Why = strings.Join(parts, " ")
		out = append(out, a)
	}
	return out
}

// markLabelState sets a label action's state from its last run and returns the closing sentence of its why.
func markLabelState(x Facts, l *business.Label, a *Action, last string) string {
	key := "label-" + l.Dataset + "-" + l.Column
	if x.Accepted[key] {
		a.State = StateRunning
		last = "Accepted: CEAP learns it in a gated run and scores each new version."
	}
	if reason, ok := x.Refused[key]; ok {
		a.State, a.Blocked = StateBlocked, RefusedWords(reason)
		last = "CEAP refused the last run: " + reason + ". Nothing learns it until the data holds enough examples."
	}
	if failed, ok := x.Failed[key]; ok {
		a.State, a.Blocked = StateBlocked, "Stopped: the model failed its checks, so nothing reads its scores"
		last = "Stopped: the last model failed its checks (" + failed + "). No score is used until a model passes."
	}
	_, refused := x.Refused[key]
	_, failed := x.Failed[key]
	if !l.Learnable() && !x.Accepted[key] && !refused && !failed {
		a.State, a.Blocked = StateBlocked, l.Unlearnable()+", so CEAP cannot learn it yet"
	}
	return last
}

// fraudCheckFields are the payment columns the Fraud check app's online check reads, as plain names.
var fraudCheckFields = []string{"amount", "oldbalanceorg", "newbalanceorig", "oldbalancedest", "newbalancedest", "type"}

// alertActions offer the next step on a scored outcome: the Fraud check app when the payments fit its online check, else a program on the flagged rows.
func alertActions(x Facts) []Action {
	f := x.Family
	var out []Action
	for i := range f.Labels {
		l := &f.Labels[i]
		alerts, ok := x.Alerts["label-"+l.Dataset+"-"+l.Column]
		if !ok || alerts == 0 {
			continue
		}
		unit := Plural(f.Noun(l.Dataset))
		a := Action{ID: "alerts-" + l.Dataset + "-" + l.Column, Kind: KindProgram, By: ByCEAP, Count: alerts, Unit: unit, Dataset: l.Dataset,
			State: StateSuggested, Title: fmt.Sprintf("Start a program on the %s %s with the alert flag", formatCount(alerts), unit),
			Why:  fmt.Sprintf("The %s model passed its gate and scored the newest version in batch. The program works on the flagged rows; nothing holds a payment online.", l.Column),
			Link: "/programs?dataset=" + f.ID}
		if fitsFraudCheck(f.Table(l.Dataset)) {
			a.Title, a.Link = "Hold risky payments with the Fraud check app", "/apps/fraud-check"
			a.Why = "The payment table has the columns the Fraud check app reads online, so the app can hold risky payments. Its fraud-risk model stays as it is."
		}
		out = append(out, a)
	}
	return out
}

func fitsFraudCheck(t business.Table) bool {
	for _, want := range fraudCheckFields {
		found := false
		for i := range t.Columns {
			found = found || packs.Plain(t.Columns[i].Name) == want
		}
		if !found {
			return false
		}
	}
	return true
}
