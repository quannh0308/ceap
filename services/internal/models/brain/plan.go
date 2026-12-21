// Package brain plans, starts and reads the outcome models CEAP learns from a family's own history.
package brain

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/home"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	LowScore    = "low-score-risk"
	ReviewText  = "review-writer"
	Repurchase  = "repurchase"
	EntityOrder = "order"
	EntityBuyer = "person's order"
	GoalRule    = "The buyer's earlier orders, most first"
	RepeatDays  = 180
)

var (
	estimateName = regexp.MustCompile(`estimat|promis|due`)
	freightName  = regexp.MustCompile(`freight|shipping|delivery(cost|fee)`)
	bodyName     = regexp.MustCompile(`message|text|body`)
	commentName  = regexp.MustCompile(`comment`)
	titleName    = regexp.MustCompile(`title|subject|headline`)
	createdName  = regexp.MustCompile(`creat|written|posted|date`)
	describeName = regexp.MustCompile(`descr`)
	invoiceName  = regexp.MustCompile(`^(invoice|invoiceno|invoiceid|orderid|orderno|ordernumber)$`)
	buyerName    = regexp.MustCompile(`customer|buyer|client|user`)
)

// Outcome is one model the family can or cannot support, with the role it lacks.
type Outcome struct {
	Name        string       `json:"name"`
	Label       string       `json:"label"`
	Entity      string       `json:"entity"`
	Rule        string       `json:"rule,omitempty"`
	Noun        string       `json:"noun,omitempty"`
	Missing     string       `json:"missing,omitempty"`
	Custom      *Custom      `json:"custom,omitempty"`
	Pack        *PackOutcome `json:"pack,omitempty"`
	Remedy      *RemedyPlan  `json:"remedy,omitempty"`
	HorizonDays int          `json:"horizonDays,omitempty"`
}

func (o Outcome) Horizon() int {
	if o.HorizonDays > 0 {
		return o.HorizonDays
	}
	return RepeatDays
}

// RemedyPlan tells the learn run how the ladder treats an outcome with a champion: its mode, and whether a retrain may run this week.
type RemedyPlan struct {
	Mode    string `json:"mode"`
	Retrain bool   `json:"retrain"`
}

// PackOutcome is a pack template another path learns or that cannot be tested fairly; the brain job skips it.
type PackOutcome struct {
	Via    string `json:"via"`
	App    string `json:"app,omitempty"`
	Reason string `json:"reason"`
}

// Custom is a goal's own outcome: an order counts when a row of the table matches the condition within the horizon.
type Custom struct {
	Table       string `json:"table"`
	Version     int    `json:"version"`
	Key         string `json:"key,omitempty"`
	Time        string `json:"time,omitempty"`
	Condition   string `json:"condition"`
	HorizonDays int    `json:"horizonDays"`
}

// Table is one pinned table of the brain plan and the columns the job reads from it.
type Table struct {
	Dataset     string `json:"dataset"`
	Version     int    `json:"version"`
	Key         string `json:"key"`
	Person      string `json:"person,omitempty"`
	Ordered     string `json:"ordered,omitempty"`
	Delivered   string `json:"delivered,omitempty"`
	Estimated   string `json:"estimated,omitempty"`
	Score       string `json:"score,omitempty"`
	Text        string `json:"text,omitempty"`
	Created     string `json:"created,omitempty"`
	Region      string `json:"region,omitempty"`
	Item        string `json:"item,omitempty"`
	Amount      string `json:"amount,omitempty"`
	Freight     string `json:"freight,omitempty"`
	Category    string `json:"category,omitempty"`
	Photos      string `json:"photos,omitempty"`
	Description string `json:"description,omitempty"`
	SpanDays    int    `json:"-"`
}

// Plan is what the brain job reads: the family tables at fixed versions and the outcomes to learn.
type Plan struct {
	Dataset  string    `json:"dataset"`
	Orders   *Table    `json:"orders,omitempty"`
	Reviews  *Table    `json:"reviews,omitempty"`
	People   *Table    `json:"people,omitempty"`
	Lines    *Table    `json:"lines,omitempty"`
	Products *Table    `json:"products,omitempty"`
	Outcomes []Outcome `json:"outcomes"`
}

var outcomeLabels = map[string]Outcome{
	LowScore: {Name: LowScore, Label: "The order gets a 1 or 2 star review", Entity: EntityOrder,
		Rule: "Days from purchase to delivery, orders not delivered at review time first", Noun: "bad reviews"},
	ReviewText: {Name: ReviewText, Label: "The buyer writes a review with text", Entity: EntityOrder,
		Rule: "The buyer's earlier written reviews", Noun: "written reviews"},
	Repurchase: {Name: Repurchase, Label: "The buyer orders again within 180 days", Entity: EntityBuyer,
		Rule: "Most recent buyers first, then most frequent", Noun: "repeat orders"},
}

// PlanOutcomes picks the outcomes the family's column roles support and the pinned tables the job reads.
func PlanOutcomes(f home.Family) Plan {
	s := f.Shop
	p := Plan{Dataset: f.ID}
	if t := pinned(f, s.Orders); t != nil && s.OrderedAt != "" {
		t.Key, t.Person, t.Ordered, t.Delivered = s.OrderKey, s.Buyer, s.OrderedAt, s.DeliveredAt
		t.Estimated = pickTime(f.Table(s.Orders), estimateName, s.DeliveredAt)
		p.Orders = t
	}
	if p.Orders == nil {
		p.Orders = invoiceOrders(f)
	}
	if t := pinned(f, s.Reviews); t != nil {
		rt := f.Table(s.Reviews)
		t.Key, t.Score = s.OrderKey, s.Score
		t.Text = pickText(rt)
		t.Created = pickTime(rt, createdName, "")
		p.Reviews = t
	}
	if t := pinned(f, s.People); t != nil {
		t.Key, t.Person, t.Region = s.PeopleKey, s.Person, s.Region
		p.People = t
	}
	if t := pinned(f, s.Lines); t != nil && s.Item != "" {
		t.Key, t.Item, t.Amount = s.OrderKey, s.Item, s.Amount
		t.Freight = pickColumn(f.Table(s.Lines), func(c dataset.ColumnProfile) bool { return c.Mean != nil && freightName.MatchString(plain(c.Name)) })
		p.Lines = t
	}
	if t := pinned(f, s.Products); t != nil {
		t.Key, t.Category, t.Photos = s.Item, s.Category, s.Photos
		t.Description = pickColumn(f.Table(s.Products), func(c dataset.ColumnProfile) bool { return describeName.MatchString(plain(c.Name)) })
		p.Products = t
	}
	if shopActive(f) {
		for _, name := range []string{LowScore, ReviewText, Repurchase} {
			o := outcomeLabels[name]
			o.Missing = p.missing(name)
			p.Outcomes = append(p.Outcomes, o)
		}
	}
	p.Outcomes = slices.Concat(p.Outcomes, labelOutcomes(f), packOutcomes(f))
	return p
}

func shopActive(f home.Family) bool { return f.ShopActive() }

// ViaLabel marks an outcome read from a label column: it is offered as a suggested action, and nothing learns it until a person accepts.
const ViaLabel = "label"

func labelOutcomes(f home.Family) []Outcome {
	out := make([]Outcome, 0, len(f.Labels))
	for i := range f.Labels {
		l := f.Labels[i]
		reason := home.DescribeLabel(f, l) + "; accept the suggested action to learn it"
		if !l.Learnable() {
			reason = home.DescribeLabel(f, l) + fmt.Sprintf("; under %d positives, so it cannot be learned yet", business.MinLabelPositives)
		}
		out = append(out, Outcome{Name: "label-" + l.Dataset + "-" + l.Column, Label: home.LabelTitle(f, l), Entity: f.Noun(l.Dataset), Rule: l.Rule,
			Pack: &PackOutcome{Via: ViaLabel, Reason: reason}})
	}
	return out
}

func packOutcomes(f home.Family) []Outcome {
	var out []Outcome
	answers := home.Answers(f)
	for i := range answers {
		a := &answers[i]
		o := Outcome{Name: a.Name, Label: a.Label, Entity: a.Entity}
		switch a.State {
		case packs.StateCanLearn:
			o.Pack = &PackOutcome{Via: a.Via, App: a.App, Reason: a.Reason}
		case packs.StateRefused:
			o.Pack = &PackOutcome{Via: packs.ViaRefused, Reason: a.Reason}
		default:
			continue
		}
		out = append(out, o)
	}
	return out
}

// WithGoals adds the goals' own outcomes to the plan, each with a rule baseline of the buyer's earlier orders.
func (p Plan) WithGoals(goals []Outcome) Plan {
	if p.Orders == nil {
		return p
	}
	for i := range goals {
		if g := goals[i]; g.Custom != nil && g.Custom.Key != "" {
			g.Rule = GoalRule
			p.Outcomes = append(p.Outcomes, g)
		}
	}
	return p
}

// Supported lists the outcomes the plan can learn.
func (p Plan) Supported() []string {
	var out []string
	for i := range p.Outcomes {
		if o := &p.Outcomes[i]; o.Missing == "" && o.Pack == nil {
			out = append(out, o.Name)
		}
	}
	return out
}

func (p Plan) Versions() map[string]int {
	out := map[string]int{}
	for _, t := range []*Table{p.Orders, p.Reviews, p.People, p.Lines, p.Products} {
		if t != nil {
			out[t.Dataset] = t.Version
		}
	}
	return out
}

func (p Plan) missing(name string) string { return p.MissingFor(name, RepeatDays) }

func (p Plan) MissingFor(name string, horizonDays int) string {
	if p.Orders == nil {
		return "an orders table with an order time"
	}
	switch name {
	case LowScore:
		return p.reviewMissing(p.Reviews != nil && p.Reviews.Score != "", "a review score")
	case ReviewText:
		return p.reviewMissing(p.Reviews != nil && p.Reviews.Text != "", "a review text")
	}
	if p.Orders.Person == "" {
		return "a buyer on each order"
	}
	if name == Repurchase && p.Orders.SpanDays > 0 && p.Orders.SpanDays < horizonDays {
		return fmt.Sprintf("%d days of data; the data covers %d days", horizonDays, p.Orders.SpanDays)
	}
	return ""
}

// invoiceOrders reads a table with an invoice or order number and a time column as an orders table, as Online Retail is.
func invoiceOrders(f home.Family) *Table {
	for _, m := range f.Members {
		key := pickColumn(m.Table, func(c dataset.ColumnProfile) bool {
			return c.Type != "double" && invoiceName.MatchString(plain(c.Name)) && c.DistinctCount >= business.MinSupport
		})
		if key == "" || m.Time == "" {
			continue
		}
		person := pickColumn(m.Table, func(c dataset.ColumnProfile) bool { return buyerName.MatchString(plain(c.Name)) })
		return &Table{Dataset: m.Dataset, Version: m.Version, Key: key, Person: person, Ordered: m.Time, SpanDays: spanDays(m.Table, m.Time)}
	}
	return nil
}

func spanDays(t business.Table, column string) int {
	c, ok := t.Column(column)
	if !ok || c.Min == nil || c.Max == nil {
		return 0
	}
	from, errA := time.Parse("2006-01-02", firstTen(*c.Min))
	to, errB := time.Parse("2006-01-02", firstTen(*c.Max))
	if errA != nil || errB != nil {
		return 0
	}
	return int(to.Sub(from).Hours()/24) + 1
}

func firstTen(s string) string { return s[:min(10, len(s))] }

func (p Plan) reviewMissing(has bool, what string) string {
	if !has {
		return "a reviews table with " + what
	}
	if p.Reviews.Created == "" {
		return "a review date"
	}
	return ""
}

func pinned(f home.Family, id string) *Table {
	if id == "" {
		return nil
	}
	t := f.Table(id)
	if t.Dataset == "" {
		return nil
	}
	return &Table{Dataset: t.Dataset, Version: t.Version}
}

func pickTime(t business.Table, re *regexp.Regexp, not string) string {
	return pickColumn(t, func(c dataset.ColumnProfile) bool {
		return c.Name != not && business.IsTime(c) && re.MatchString(plain(c.Name))
	})
}

func pickText(t business.Table) string {
	for _, re := range []*regexp.Regexp{bodyName, commentName} {
		if name := pickColumn(t, func(c dataset.ColumnProfile) bool {
			return c.Type == "string" && re.MatchString(plain(c.Name)) && !titleName.MatchString(plain(c.Name))
		}); name != "" {
			return name
		}
	}
	return ""
}

func pickColumn(t business.Table, keep func(c dataset.ColumnProfile) bool) string {
	for i := range t.Columns {
		if keep(t.Columns[i]) {
			return t.Columns[i].Name
		}
	}
	return ""
}

func plain(name string) string {
	return strings.NewReplacer("_", "", " ", "").Replace(strings.ToLower(name))
}
