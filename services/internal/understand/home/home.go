package home

import (
	"cmp"
	"fmt"
	"math"
	"strings"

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
	Label   string
	Value   float64
	Unit    string
	Note    string
	Dataset string
}

type Content struct {
	Label, Dataset, Noun string
	Rows                 int64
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
	Outliers     []business.Fact
	Answers      []packs.Answer
	Pages        Pages
	Numbers      Numbers
}

func BuildHome(x Facts) Home {
	f := x.Family
	n := FamilyNumbers(f)
	h := Home{Sentence: describeFamily(f, n), Completeness: Completeness(f), Issues: x.Issues, Headline: buildHeadline(x, n), Numbers: n}
	if len(h.Issues) > MaxIssues {
		h.Issues = h.Issues[:MaxIssues]
	}
	for _, t := range n.Tables {
		h.Contains = append(h.Contains, Content{Label: t.Dataset + ", " + Plural(t.Noun), Dataset: t.Dataset, Rows: t.Rows, Noun: t.Noun})
	}
	h.Notes = buildNotes(x)
	h.StandsOut, h.Outliers = pickStandsOut(dropNotCollected(f, x.Questions))
	h.Answers, h.Pages = x.Answers, FindPages(f)
	all := SuggestActions(x)
	h.Actions = all[:min(TopActions, len(all))]
	return h
}

func describeFamily(f Family, n Numbers) string {
	if line, ok := describePackFamily(f); ok && len(f.Members) == 1 {
		return line
	}
	if IsLookup(f) {
		return "A lookup of " + CountOf(n.Rows, f.Noun(f.ID)) + "."
	}
	kind := familyKind(f)
	span := ""
	if from, to, ok := n.Span(); ok {
		span = ", " + spanWords(from, to)
	}
	out := describeKind(kind, n, span)
	if n.Trimmed > 0 && span != "" {
		out += fmt.Sprintf(" About %s rows dated outside this range are left out.", formatCount(n.Trimmed))
	}
	return out
}

// IsLookup is a family of one table with no time column, no outcome to learn and a key unique on its rows: each row names one thing other
// data joins, so it has no span and no kind of business.
func IsLookup(f Family) bool {
	if len(f.Members) != 1 || len(f.Labels) > 0 || f.Members[0].Time != "" || len(f.Members[0].Key) != 1 || f.Members[0].Rows == 0 {
		return false
	}
	c, ok := f.Members[0].Column(f.Members[0].Key[0])
	return ok && float64(c.DistinctCount) >= 0.98*float64(f.Members[0].Rows)
}

// describeKind says what the data is in one short line: the kind and its count, or with no kind its rows by name.
func describeKind(kind string, n Numbers, span string) string {
	single := len(n.Tables) == 1
	switch {
	case kind != "" && single:
		return fmt.Sprintf("%s: %s%s.", kind, CountOf(n.Rows, n.Tables[0].Noun), span)
	case kind != "":
		return fmt.Sprintf("%s: %s rows in %d tables%s. %s.", kind, formatCount(n.Rows), len(n.Tables), span, describeLargest(n))
	case single && n.Tables[0].Noun != "" && n.Tables[0].Noun != "row":
		if span == "" {
			return capitalise(Plural(n.Tables[0].Noun)) + "."
		}
		if !strings.Contains(span, " to ") {
			return capitalise(Plural(n.Tables[0].Noun)) + " in " + strings.TrimPrefix(span, ", ") + "."
		}
		return capitalise(Plural(n.Tables[0].Noun)) + " from " + strings.TrimPrefix(span, ", ") + "."
	case single:
		return CountOf(n.Rows, "row") + span + "."
	}
	return fmt.Sprintf("%s rows in %d tables%s. %s.", formatCount(n.Rows), len(n.Tables), span, describeLargest(n))
}

func capitalise(s string) string {
	if s == "" {
		return s
	}
	return strings.ToUpper(s[:1]) + s[1:]
}

// familyKind is the first words of line 1: the shop's or an active domain pack's own word, else none.
func familyKind(f Family) string {
	if f.Shop.HasItems() {
		return "An online store"
	}
	for ip := range f.Group.Packs {
		if p := &f.Group.Packs[ip]; p.Domain() && p.Family != "" {
			return p.Family
		}
	}
	return ""
}

func describeLargest(n Numbers) string {
	t := n.Table(n.Largest)
	return fmt.Sprintf("Most are %s (%s)", Plural(t.Noun), formatCount(t.Rows))
}

// SpanDates is the first and last date of the family's event tables, as YYYY-MM-DD.
func SpanDates(f Family) (from, to string, ok bool) {
	n := FamilyNumbers(f)
	return n.From, n.To, n.From != "" && n.To != ""
}

func firstDate(s string) string {
	if len(s) >= 10 {
		return s[:10]
	}
	return s
}

func buildHeadline(x Facts, n Numbers) []Headline {
	f := x.Family
	first := Headline{Label: Plural(cmp.Or(n.Table(f.ID).Noun, "row")), Value: float64(n.Rows), Unit: "count", Dataset: f.ID}
	if len(n.Tables) > 1 {
		first.Label, first.Dataset = fmt.Sprintf("rows in %d tables", len(n.Tables)), ""
		first.Note = strings.ToLower(describeLargest(n)[:1]) + describeLargest(n)[1:]
	}
	if from, to, ok := n.Span(); ok {
		first.Note = strings.TrimPrefix(first.Note+"; "+spanWords(from, to), "; ")
	}
	out := []Headline{first}
	if p, ok := productsHeadline(x); ok {
		out = append(out, p)
	}
	if c := x.Customers; c != nil && c.People > 0 {
		out = append(out, Headline{Label: "people", Value: float64(c.People), Unit: "count", Note: describePeople(f, *c)})
	}
	out = append(out, Headline{Label: "of values filled", Value: Completeness(f), Unit: "share"})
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
		if !x.Family.ShopActive() {
			break
		}
		if n, ok := judgeRelation(x.Family, x.Questions[i]); ok {
			out = append(out, n)
			break
		}
	}
	if c := x.Customers; c != nil && c.People > 0 && float64(c.Repeat) < 0.1*float64(c.People) {
		out = append(out, fmt.Sprintf("Only %.1f%% of people bought more than once, so most sales come from first-time buyers.", 100*float64(c.Repeat)/float64(c.People)))
	}
	return out[:min(len(out), MaxNotes)]
}

func judgeRelation(f Family, fact business.Fact) (string, bool) {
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
	table := f.ID
	if ids := strings.Fields(fact.Dataset); len(ids) > 0 && f.Nouns[ids[0]] != "" {
		table = ids[0]
	}
	rows := Plural(f.Noun(table))
	return fmt.Sprintf("%s with %s %s took %.1f days from %s to %s, against %.1f days at %s %s: slower %s got a lower %s in this data.",
		strings.ToUpper(rows[:1])+rows[1:], score, hi.Label, hi.Value, from, to, lo.Value, score, lo.Label, rows, score), true
}

// DescribeSpan says what the family counts and the time it covers, such as "443,707 rows in 5 tables, Sep 2016 to Oct 2018".
func DescribeSpan(f Family) string {
	n := FamilyNumbers(f)
	out := fmt.Sprintf("%s rows in %d tables", formatCount(n.Rows), len(n.Tables))
	if len(n.Tables) == 1 {
		out = CountOf(n.Rows, n.Tables[0].Noun)
	}
	if from, to, ok := n.Span(); ok {
		out += ", " + spanWords(from, to)
	}
	return out
}

// spanWords is a month range, or the one month when the data starts and ends in it.
func spanWords(from, to string) string {
	if from == to {
		return from
	}
	return from + " to " + to
}

func FormatCount(n int64) string { return formatCount(n) }

var packKinds = map[string]string{"transaction": "Payments", "client": "Bank clients", "account": "Bank accounts", "card": "Cards", "loan": "Loans"}

// describePackFamily writes line 1 from the active domain pack, such as "Payments: 5,000 transactions from about 1,230 sender accounts, 57 marked as fraud (1.1%).".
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
			out += clientsText(c.DistinctCount, main.Rows, senderWord(c.Name))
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

// clientsText words a profile's distinct count, an estimate: near one per row it says so, else it rounds to three
// figures.
func clientsText(distinct, rows int64, word string) string {
	if float64(distinct) >= 0.99*float64(rows) {
		return fmt.Sprintf(" from nearly as many %s", word)
	}
	return fmt.Sprintf(" from about %s %s", formatCount(roundFigures(distinct, 3)), word)
}

func roundFigures(n int64, figures int) int64 {
	if n <= 0 {
		return n
	}
	p := math.Pow(10, math.Floor(math.Log10(float64(n)))-float64(figures-1))
	return int64(math.Round(float64(n)/p) * p)
}

func senderWord(col string) string {
	if strings.Contains(col, "orig") {
		return "sender accounts"
	}
	return "clients"
}

// dropNotCollected leaves out a relation fact about a column the source does not collect: a stored fact mined
// before the miner skipped such columns compares 30 filled rows with every row.
func dropNotCollected(f Family, facts []business.Fact) []business.Fact {
	out := make([]business.Fact, 0, len(facts))
	for i := range facts {
		q := &facts[i]
		if q.Kind == "relation" && len(q.Columns) > 0 {
			if c, ok := f.Table(q.Dataset).Column(q.Columns[0]); ok && business.NotCollected(c) {
				continue
			}
		}
		out = append(out, *q)
	}
	return out
}
