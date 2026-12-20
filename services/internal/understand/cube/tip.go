package cube

import (
	"fmt"
	"slices"

	"github.com/quannh0308/ceap/services/internal/understand/business"
)

// TipOutcome is the outcome every taxi family learns: a card ride tips 20% of its fare or more.
const TipOutcome = "taxi-tip"

// TipSpec is the tip outcome of a trip table: its label condition, the card rides it is about, the columns that give
// it away and the place its rule rates by. ok is false when the table has no tip, fare or card payment column.
type TipSpec struct {
	Table, Condition, Population, Rule string
	Leakage                            []string
}

// FindTipSpec reads the tip outcome from a trip plan, the same rule for every taxi family.
func FindTipSpec(p Plan, t business.Table) (TipSpec, bool) {
	if p.Shape != ShapeTrip || p.Amount == "" || p.Card == "" || p.CardValue == "" {
		return TipSpec{}, false
	}
	i := slices.IndexFunc(p.Measures, func(m string) bool { return tipName.MatchString(m) })
	if i < 0 {
		return TipSpec{}, false
	}
	tip := p.Measures[i]
	value := p.CardValue
	if c, ok := t.Column(p.Card); ok && !numeric(c) {
		value = "'" + p.CardValue + "'"
	}
	out := TipSpec{Table: p.Dataset, Condition: fmt.Sprintf("%s >= 0.2 * %s", tip, p.Amount), Population: fmt.Sprintf("%s = %s", p.Card, value),
		Rule: p.Place, Leakage: []string{tip}}
	if _, ok := t.Column("total_amount"); ok {
		out.Leakage = append(out.Leakage, "total_amount")
	}
	return out, true
}
