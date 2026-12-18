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
		if x.Accepted["label-"+l.Dataset+"-"+l.Column] {
			a.State = StateRunning
			parts[len(parts)-1] = "Accepted: CEAP learns it in a gated run and scores each new version."
		}
		if !l.Learnable() {
			a.State, a.Blocked = StateBlocked, fmt.Sprintf("%s positives, under %d, so CEAP cannot learn it yet", formatCount(l.Positives), business.MinLabelPositives)
		}
		a.Why = strings.Join(parts, " ")
		out = append(out, a)
	}
	return out
}
