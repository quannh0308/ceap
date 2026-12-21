// Package domain names what a family's data is in the world, from the playbook's closed list, and checks the
// playbook's practices of that domain on the family's own data. Code decides every result; a model only picks a
// domain from the list, and only when the columns have meanings.
package domain

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/playbook"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
)

const (
	NotRecognised = "not_recognised"
	Other         = playbook.Other

	StatePicked        = "picked"
	StateOwner         = "owner"
	StateOther         = "other"
	StateNotRecognised = "not_recognised"

	ReasonNoMeanings = "the columns have no meanings"
	ReasonSimulated  = "the data says it is simulated, so only its owner can say what business it stands for"
	maxLookupValues  = 20
	// PickFormat is the version of the pick rules; a record of an older format is picked again.
	PickFormat = 2
)

var simulated = regexp.MustCompile(`(?i)\b(synthetic|simulat\w*|generated|fake)\b`)

// Lookup is one accepted outside table the family joins, with up to 20 values of its name column.
type Lookup struct {
	Dataset string   `json:"dataset"`
	Column  string   `json:"column"`
	Values  []string `json:"values"`
}

// Input is what the domain step reads of one family state: its cube plans with the main table's first, column
// meanings keyed by table and column, story shape line, outside lookups and pack. Countries and Currencies are the
// values of a country or currency column, when one exists.
type Input struct {
	Family     string            `json:"family"`
	State      string            `json:"state"`
	Main       string            `json:"main,omitempty"`
	Plans      []cube.Plan       `json:"plans"`
	Meanings   map[string]string `json:"meanings"`
	StoryLine  string            `json:"storyLine,omitempty"`
	Lookups    []Lookup          `json:"lookups,omitempty"`
	Countries  []string          `json:"countries,omitempty"`
	Currencies []string          `json:"currencies,omitempty"`
	Pack       string            `json:"pack,omitempty"`
	Owner      *Choice           `json:"owner,omitempty"`
}

// Choice is the owner's pick of a domain, kept across versions.
type Choice struct {
	Domain string `json:"domain"`
	Person string `json:"person"`
	At     string `json:"at"`
}

// Pick is the domain of one family state, where it came from and the place it is in.
type Pick struct {
	Family    string   `json:"family"`
	State     string   `json:"state"`
	Domain    string   `json:"domain"`
	How       string   `json:"how"`
	Reason    string   `json:"reason,omitempty"`
	Columns   []string `json:"columns,omitempty"`
	Fields    []string `json:"fields,omitempty"`
	Place     string   `json:"place,omitempty"`
	ModelUsed bool     `json:"modelUsed"`
	CostUSD   float64  `json:"costUsd,omitempty"`
	Format    int      `json:"format,omitempty"`
}

// Picker runs the domain step; Model is called only when the columns have meanings.
type Picker struct {
	Model  Model
	Budget Budget
	Unit   string
}

// PickDomain names the family's domain: the owner's choice wins; empty meanings give not recognised with no model
// call; else the model picks from the closed list and code checks the domain's signals on the cube plans.
func (p *Picker) PickDomain(ctx context.Context, in *Input) (Pick, error) {
	out := Pick{Family: in.Family, State: in.State, Place: PlaceOf(in), Format: PickFormat}
	switch {
	case in.Owner != nil:
		out.Domain, out.How, out.Reason = in.Owner.Domain, StateOwner, "picked by "+in.Owner.Person
		return out, nil
	case len(in.Meanings) == 0:
		out.Domain, out.How, out.Reason = NotRecognised, StateNotRecognised, ReasonNoMeanings
		if d, cols, ok := onlySignalMatch(in); ok {
			out.Domain, out.How, out.Reason, out.Columns, out.Fields = d, StatePicked, "", cols, fieldWords(in.Plans[:1], cols)
		}
		return out, nil
	}
	reply, cost, err := p.ask(ctx, in)
	out.ModelUsed, out.CostUSD = true, cost
	if err != nil {
		return Pick{}, err
	}
	out.Domain, out.How = reply.Domain, StatePicked
	cols, why := refusal(in, reply)
	out.Columns, out.Fields = cols, fieldWords(in.Plans, cols)
	if why != "" {
		out.Domain, out.How, out.Reason = Other, StateOther, why
	}
	return out, nil
}

// onlySignalMatch is the one playbook domain whose signals the main table's plan holds, such as subscribers with a
// churn outcome, when no column has a meaning for the model to read; two or more domains that match, as transactions
// do, or simulated data, give none.
func onlySignalMatch(in *Input) (domain string, cols []string, ok bool) {
	ds, err := playbook.Domains()
	if err != nil || len(in.Plans) == 0 || isSimulated(in) {
		return "", nil, false
	}
	var found []string
	for i := range ds {
		if p, matched := matchingPlan(in.Plans[:1], ds[i].Signals); matched {
			found, cols = append(found, ds[i].ID), FieldColumns(p, ds[i].Signals.Fields)
		}
	}
	if len(found) != 1 {
		return "", nil, false
	}
	return found[0], cols, true
}

// refusal is why code turns the model's pick into other, or empty when the pick stands, with the signal columns the
// model named; columns that are not the domain's signals are dropped, since the model often lists every column it read.
func refusal(in *Input, r Reply) (cols []string, why string) {
	if r.Domain == Other {
		return nil, "the model found no domain of the list in it: " + r.Why
	}
	d, ok := playbook.Find(r.Domain)
	if !ok {
		return nil, fmt.Sprintf("the model named %q, which is not a domain of the list", r.Domain)
	}
	if isSimulated(in) {
		return nil, ReasonSimulated
	}
	plan, ok := matchingPlan(in.Plans, d.Signals)
	if !ok {
		return nil, fmt.Sprintf("its data lacks the signals of %s (%s with %v)", d.Title, d.Signals.Shape, d.Signals.Fields)
	}
	allowed := FieldColumns(plan, d.Signals.Fields)
	for _, c := range r.Columns {
		if i := slices.IndexFunc(allowed, func(a string) bool { return strings.EqualFold(a, bareColumn(c)) }); i >= 0 {
			cols = append(cols, allowed[i])
		}
	}
	if len(cols) == 0 && namesOtherTable(in, plan, r.Columns) {
		return allowed, ""
	}
	if len(cols) == 0 {
		return nil, fmt.Sprintf("the model named no %s column of the plan (it named %s)", d.Title, strings.Join(r.Columns, ", "))
	}
	return cols, ""
}

// namesOtherTable is whether every column the model named is a column of another family table than the signal plan's,
// named with its table and with a meaning, as when it reads Olist from olist_orders while the signals sit on the order
// lines' plan: the pick then rests on that plan's signal columns.
func namesOtherTable(in *Input, plan *cube.Plan, cols []string) bool {
	for _, c := range cols {
		c = strings.TrimSpace(c)
		table, _, qualified := strings.Cut(c, ".")
		if _, meant := in.Meanings[c]; !qualified || !meant || table == plan.Dataset {
			return false
		}
	}
	return len(cols) > 0
}

// bareColumn is a column name without the table name the model may put before it, as in card_history.amount.
func bareColumn(c string) string {
	_, after, found := strings.Cut(strings.TrimSpace(c), ".")
	if found {
		return after
	}
	return strings.TrimSpace(c)
}

func isSimulated(in *Input) bool {
	if simulated.MatchString(in.StoryLine) || simulated.MatchString(in.Pack) {
		return true
	}
	for _, m := range in.Meanings {
		if simulated.MatchString(m) {
			return true
		}
	}
	return false
}

// matchingPlan is the first cube plan of the shape with every signal field set.
func matchingPlan(plans []cube.Plan, s playbook.Signals) (*cube.Plan, bool) {
	for i := range plans {
		if plans[i].Shape == s.Shape && len(FieldColumns(&plans[i], s.Fields)) == len(s.Fields) {
			return &plans[i], true
		}
	}
	return nil, false
}

// fieldOrder is the order the cube plan fields are read and named in.
var fieldOrder = []string{"Time", "End", "Place", "Type", "Amount", "Distance", "Level", "Source", "Template", "Tenure", "Outcome", "Card"}

var fieldNames = map[string]string{"Time": "time", "End": "end time", "Place": "place", "Type": "type", "Amount": "amount",
	"Distance": "distance", "Level": "level", "Source": "source", "Template": "template", "Tenure": "tenure", "Outcome": "outcome", "Card": "card"}

// fieldWords are the plain names of the plan fields the given columns fill, in the plan's field order, so the brief
// says "the time and the amount" rather than the column ids.
func fieldWords(plans []cube.Plan, cols []string) []string {
	var out []string
	for i := range plans {
		for _, f := range fieldOrder {
			if c := FieldColumns(&plans[i], []string{f}); len(c) == 1 && slices.Contains(cols, c[0]) && !slices.Contains(out, fieldNames[f]) {
				out = append(out, fieldNames[f])
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return out
}

// FieldColumns are the plan's columns for the named fields, leaving out fields the plan does not set.
func FieldColumns(p *cube.Plan, fields []string) []string {
	byField := map[string]string{"Time": p.Time, "End": p.End, "Place": p.Place, "Type": p.Type, "Amount": p.Amount,
		"Distance": p.Distance, "Level": p.Level, "Source": p.Source, "Template": p.Template, "Tenure": p.Tenure,
		"Outcome": p.Outcome, "Card": p.Card}
	var out []string
	for _, f := range fields {
		if c := byField[f]; c != "" {
			out = append(out, c)
		}
	}
	return out
}
