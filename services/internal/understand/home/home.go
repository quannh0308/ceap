package home

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	MaxHeadline = 4
	MaxNotes    = 2
	TopActions  = 3
)

type Headline struct {
	Label string
	Value float64
	Unit  string
	Note  string
}

type Content struct {
	Label, Dataset string
	Rows           int64
}

// Home is the summary of a family on one screen.
type Home struct {
	Sentence     string
	Headline     []Headline
	Contains     []Content
	Notes        []string
	Completeness float64
	Issues       []Issue
	Actions      []Action
	StandsOut    []business.Fact
	Answers      []packs.Answer
	Pages        Pages
}

var roleLabels = map[string]string{
	RoleOrders: "Orders", RoleLines: "Order lines", RoleProducts: "Products", RoleCustomers: "Customers",
	RoleReviews: "Reviews", RoleEvents: "Events", RoleOther: "Records",
}

func BuildHome(x Facts) Home {
	f := x.Family
	h := Home{Sentence: describeFamily(f), Completeness: Completeness(f), Issues: x.Issues, Headline: buildHeadline(x)}
	if len(h.Issues) > MaxIssues {
		h.Issues = h.Issues[:MaxIssues]
	}
	for _, m := range f.Members {
		h.Contains = append(h.Contains, Content{Label: describeMember(f, m), Dataset: m.Dataset, Rows: m.Rows})
	}
	h.Notes = buildNotes(x)
	h.StandsOut, h.Answers, h.Pages = pickStandsOut(x.Questions), x.Answers, FindPages(f)
	all := SuggestActions(x)
	h.Actions = all[:min(TopActions, len(all))]
	return h
}

func describeFamily(f Family) string {
	if line, ok := describePackFamily(f); ok {
		return line
	}
	main := f.Table(f.ID)
	kind := "A dataset"
	if f.Shop.HasItems() {
		kind = "An online store"
	}
	tables := fmt.Sprintf("in %d linked tables", len(f.Members))
	if len(f.Members) == 1 {
		tables = "in 1 table"
	}
	span := ""
	if from, to, ok := timeSpan(f); ok {
		span = fmt.Sprintf(" from %s to %s", from, to)
	}
	return fmt.Sprintf("%s: %s %s%s, %s.", kind, formatCount(main.Rows), mainUnit(f), span, tables)
}

func timeSpan(f Family) (from, to string, ok bool) {
	main := f.Table(f.ID)
	c, found := main.Column(main.Time)
	if !found || c.Min == nil || c.Max == nil {
		return "", "", false
	}
	a, errA := time.Parse("2006-01-02", firstDate(*c.Min))
	b, errB := time.Parse("2006-01-02", firstDate(*c.Max))
	if errA != nil || errB != nil {
		return "", "", false
	}
	return a.Format("Jan 2006"), b.Format("Jan 2006"), true
}

// SpanDates is the first and last date of the main table's time column, as YYYY-MM-DD.
func SpanDates(f Family) (from, to string, ok bool) {
	main := f.Table(f.ID)
	c, found := main.Column(main.Time)
	if !found || c.Min == nil || c.Max == nil {
		return "", "", false
	}
	return firstDate(*c.Min), firstDate(*c.Max), true
}

func firstDate(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func describeMember(f Family, m Member) string {
	s := f.Shop
	var parts []string
	switch m.Role {
	case RoleOrders:
		parts = []string{s.Status, s.OrderedAt}
	case RoleLines:
		parts = []string{s.Item, s.Amount}
	case RoleProducts:
		parts = []string{s.Category, s.Photos}
	case RoleCustomers:
		parts = []string{s.Region}
	case RoleReviews:
		parts = []string{s.Score}
	}
	var named []string
	for _, p := range parts {
		if p != "" && m.Dataset != "" {
			if _, ok := m.Column(p); ok {
				named = append(named, labelColumn(m.Role, p))
			}
		}
	}
	label := roleLabels[m.Role]
	if len(named) > 0 {
		label += " (" + strings.Join(named, ", ") + ")"
	}
	return label
}

func buildHeadline(x Facts) []Headline {
	f := x.Family
	out := []Headline{{Label: mainUnit(f), Value: float64(mainRows(f)), Unit: "count"}}
	if from, to, ok := timeSpan(f); ok {
		out[0].Note = from + " to " + to
	}
	if p, ok := productsHeadline(x); ok {
		out = append(out, p)
	}
	if c := x.Customers; c != nil && c.People > 0 {
		out = append(out, Headline{Label: "people", Value: float64(c.People), Unit: "count", Note: describePeople(f, *c)})
	}
	out = append(out, Headline{Label: "complete", Value: Completeness(f), Unit: "share"})
	if len(out) > MaxHeadline {
		out = out[:MaxHeadline]
	}
	return out
}

func productsHeadline(x Facts) (Headline, bool) {
	f := x.Family
	if f.Shop.Products == "" || f.ID == f.Shop.Products {
		return Headline{}, false
	}
	if r := x.Rollup; r != nil && r.Rows > 0 && r.Status == StateReady {
		return Headline{Label: "products", Value: float64(r.Rows), Unit: "count", Note: formatCount(r.Filters["no_review"]) + " with no review"}, true
	}
	rows := f.Table(f.Shop.Products).Rows
	return Headline{Label: "products", Value: float64(rows), Unit: "count", Note: "review counts are being built"}, rows > 0
}

func describePeople(f Family, c Customers) string {
	if f.Shop.People == "" {
		return formatCount(c.Repeat) + " bought more than once"
	}
	ids := f.Table(f.Shop.People).Rows
	if ids <= c.People {
		return formatCount(c.Repeat) + " bought more than once"
	}
	return formatCount(ids) + " customer ids; one person can have several"
}

func buildNotes(x Facts) []string {
	var out []string
	for i := range x.Questions {
		if n, ok := judgeRelation(x.Questions[i]); ok {
			out = append(out, n)
			break
		}
	}
	if c := x.Customers; c != nil && c.People > 0 && float64(c.Repeat) < 0.1*float64(c.People) {
		out = append(out, fmt.Sprintf("Only %.1f%% of people bought more than once, so most sales come from first-time buyers.", 100*float64(c.Repeat)/float64(c.People)))
	}
	return out[:min(len(out), MaxNotes)]
}

func judgeRelation(fact business.Fact) (string, bool) {
	if fact.Kind != "relation" || len(fact.Columns) != 3 || len(fact.Chart) < 2 {
		return "", false
	}
	hi, lo := fact.Chart[0], fact.Chart[0]
	for _, b := range fact.Chart {
		if b.Value > hi.Value {
			hi = b
		}
		if b.Value < lo.Value {
			lo = b
		}
	}
	score, from, to := words(fact.Columns[0]), labelColumn(RoleOrders, fact.Columns[1]), labelColumn(RoleOrders, fact.Columns[2])
	return fmt.Sprintf("Orders with %s %s took %.1f days from %s to %s, against %.1f days at score %s: slower orders got lower scores in this data.",
		score, hi.Label, hi.Value, from, to, lo.Value, lo.Label), true
}

// DescribeSpan says what the main table counts and the time it covers, such as "99,441 orders, Sep 2016 to Oct 2018".
func DescribeSpan(f Family) string {
	out := formatCount(mainRows(f)) + " " + mainUnit(f)
	if from, to, ok := timeSpan(f); ok {
		out += ", " + from + " to " + to
	}
	return out
}

func FormatCount(n int64) string { return formatCount(n) }

var packKinds = map[string]string{"transaction": "Payments", "client": "Bank clients", "account": "Bank accounts", "card": "Cards", "loan": "Loans"}

// describePackFamily writes line 1 from the active domain pack, such as "Payments: 5,000 transactions from 5,000 sender accounts, 57 marked as fraud (1.1%).".
func describePackFamily(f Family) (string, bool) {
	main := f.Table(f.ID)
	names := make([]string, 0, len(main.Columns))
	for i := range main.Columns {
		names = append(names, main.Columns[i].Name)
	}
	for ip := range f.Group.Packs {
		p := &f.Group.Packs[ip]
		noun := p.Noun(names)
		kind, ok := packKinds[noun]
		if !p.Domain() || !ok {
			continue
		}
		out := fmt.Sprintf("%s: %s %ss", kind, formatCount(main.Rows), noun)
		if c, ok := packColumn(p, main, "client"); ok {
			out += fmt.Sprintf(" from %s %s", formatCount(min(c.DistinctCount, main.Rows)), senderWord(c.Name))
		}
		if c, ok := packColumn(p, main, "fraud_flag"); ok && c.Mean != nil {
			out += fmt.Sprintf(", %s marked as fraud (%.1f%%)", formatCount(int64(math.Round(*c.Mean*float64(main.Rows)))), *c.Mean*100)
		}
		return out + ".", true
	}
	return "", false
}

func packColumn(p *packs.Pack, t business.Table, role string) (dataset.ColumnProfile, bool) {
	r, ok := p.Role(role)
	for i := range t.Columns {
		if ok && r.Matches(packs.Plain(t.Columns[i].Name)) {
			return t.Columns[i], true
		}
	}
	return dataset.ColumnProfile{}, false
}

func senderWord(col string) string {
	if strings.Contains(col, "orig") {
		return "sender accounts"
	}
	return "clients"
}
