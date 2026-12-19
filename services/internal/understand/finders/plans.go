package finders

import (
	"regexp"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

var (
	codeName = regexp.MustCompile(`(?i)^(mcc|merchant_?(category|code)|category_?code)$`)
	chipName = regexp.MustCompile(`(?i)chip`)
	chipWord = regexp.MustCompile(`(?i)^chip`)
)

// ProfilePlan is the profiles job's --plan: the entity kind and the columns each measure reads. A label column is
// passed only as a label, never as a measure.
type ProfilePlan struct {
	Kind string `json:"kind"`
	// Noun names one entity in the profile rows when it differs from the kind, such as an account of a transaction table.
	Noun      string   `json:"noun,omitempty"`
	Key       string   `json:"key,omitempty"`
	Time      string   `json:"time,omitempty"`
	Amount    string   `json:"amount,omitempty"`
	Distance  string   `json:"distance,omitempty"`
	Code      string   `json:"code,omitempty"`
	Flag      string   `json:"flag,omitempty"`
	FlagValue string   `json:"flagValue,omitempty"`
	FlagName  string   `json:"flagName,omitempty"`
	Since     string   `json:"since,omitempty"`
	Measures  []string `json:"measures,omitempty"`
	Labels    []string `json:"labels,omitempty"`
	Lookups   []Lookup `json:"lookups,omitempty"`
	Joins     []Join   `json:"joins,omitempty"`
}

// Lookup reads a number of the table a customer row points at on a shared column, such as a plan's monthly fee.
type Lookup struct {
	Dataset string `json:"dataset"`
	On      string `json:"on"`
	Column  string `json:"column"`
	Measure string `json:"measure"`
}

// Join counts the rows of a table that points at the customer, per week of its span or in total.
type Join struct {
	Dataset string `json:"dataset"`
	Key     string `json:"key"`
	Measure string `json:"measure"`
	Per     string `json:"per"`
	Time    string `json:"time,omitempty"`
}

// addPlans sets what the jobs read besides the pick: the cube plan for the change finder, the label for the entity
// anomalies, the merchant code column and the profile plan.
func (p *Picked) addPlans(t business.Table, plan cube.Plan) {
	p.CubePlan, p.Label, p.LabelValue, p.Code = plan, plan.Outcome, plan.OutcomeValue, codeColumn(t, plan)
	if !p.Profiles {
		return
	}
	labels := []string{}
	if plan.Outcome != "" {
		labels = append(labels, plan.Outcome)
	}
	switch p.EntityKind {
	case "zone":
		p.ProfilePlan = &ProfilePlan{Kind: "zone", Distance: plan.Distance, Amount: plan.Amount}
	case "template":
		p.ProfilePlan = &ProfilePlan{Kind: "template"}
	case "card", "account", "sender":
		pp := &ProfilePlan{Kind: "card", Key: p.Entity, Amount: plan.Amount, Code: p.Code, Labels: labels}
		if p.EntityKind != "card" {
			pp.Noun = p.EntityKind
		}
		if plan.TimeKind == cube.TimeCalendar {
			pp.Time = plan.Time
		}
		pp.Flag, pp.FlagValue = chipColumn(t)
		if pp.Flag != "" {
			pp.FlagName = "chip"
		}
		p.ProfilePlan = pp
	case "customer":
		pp := &ProfilePlan{Kind: "customer", Key: p.Entity, Labels: labels}
		for _, m := range append([]string{plan.Tenure}, plan.Measures...) {
			if m != "" && m != plan.Outcome && m != p.Entity && !strings.HasPrefix(m, "_") {
				pp.Measures = append(pp.Measures, m)
			}
		}
		p.ProfilePlan = pp
	}
}

func codeColumn(t business.Table, plan cube.Plan) string {
	for i := range t.Columns {
		if codeName.MatchString(t.Columns[i].Name) {
			return t.Columns[i].Name
		}
	}
	return plan.Type
}

func chipColumn(t business.Table) (column, value string) {
	for i := range t.Columns {
		c := t.Columns[i]
		if !chipName.MatchString(c.Name) {
			continue
		}
		for _, v := range c.TopValues {
			if chipWord.MatchString(v.Value) {
				return c.Name, v.Value
			}
		}
	}
	return "", ""
}
