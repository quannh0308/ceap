package domain

import (
	"slices"

	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	DataInForce    = "in_force"
	DataAgainst    = "against"
	DataAgrees     = "agrees"
	DataNotChecked = "not_checked"

	SetterYou    = "you"
	SetterNotYou = "not_you"

	WhyPriceSetter = "price_setter"
	WhyRole        = "role"
)

// CheckResult is one check of a practice on one family state.
type CheckResult struct {
	ID       string             `json:"id"`
	Result   string             `json:"result"`
	Numbers  map[string]float64 `json:"numbers,omitempty"`
	Strength string             `json:"strength,omitempty"`
	Reason   string             `json:"reason,omitempty"`
}

// PracticeState is a practice on one family state: what the data says of it and who sets it.
type PracticeState struct {
	Domain       string        `json:"domain"`
	Practice     string        `json:"practice"`
	Data         string        `json:"data"`
	Setter       string        `json:"setter"`
	SetterName   string        `json:"setterName,omitempty"`
	SetterReason string        `json:"setterReason,omitempty"`
	Checks       []CheckResult `json:"checks"`
}

// DataState sets the data state from the check results; the first matching row wins.
func DataState(results []CheckResult) string {
	has := func(r string) bool {
		return slices.ContainsFunc(results, func(c CheckResult) bool { return c.Result == r })
	}
	switch {
	case has(ResultInForce):
		return DataInForce
	case has(ResultAgainst):
		return DataAgainst
	case has(ResultAgrees):
		return DataAgrees
	}
	return DataNotChecked
}

// WhoSets says whether the owner sets the practice: not when the playbook names a price setter for the place and the
// practice pulls the price lever, nor when the owner's role does not hold the practice's lever.
func WhoSets(d *playbook.Domain, p *playbook.Practice, place string, role cube.Role) (setter, name, why string) {
	if ps, ok := d.PriceSetterFor(place); ok && p.Lever == cube.ActSetPrice {
		return SetterNotYou, ps.Name, WhyPriceSetter
	}
	if !slices.Contains(role.Acts, p.Lever) {
		return SetterNotYou, "", WhyRole
	}
	return SetterYou, "", ""
}
