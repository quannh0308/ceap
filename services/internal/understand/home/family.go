// Package home builds the data home of a dataset family: what it holds, how good it is and what to do next.
package home

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/packs"
)

const (
	RoleOrders    = "orders"
	RoleLines     = "lines"
	RoleProducts  = "products"
	RoleCustomers = "customers"
	RoleReviews   = "reviews"
	RoleEvents    = "events"
	RoleOther     = "other"
)

var (
	personName   = regexp.MustCompile(`customer|person|user|nameorig|buyer|client`)
	itemName     = regexp.MustCompile(`product|item|stock|sku|article`)
	statusName   = regexp.MustCompile(`status`)
	orderName    = regexp.MustCompile(`^(order|invoice|transaction|basket|receipt)(id|no|number)?$`)
	amountName   = regexp.MustCompile(`amount|value|price|total|payment|spend|revenue`)
	quantityName = regexp.MustCompile(`quantity|qty|units`)
	photoName    = regexp.MustCompile(`photo|image|picture`)
	categoryName = regexp.MustCompile(`categor|type|group|class`)
	itemLabel    = regexp.MustCompile(`^(description|desc|title|(product|item|article)?name)$`)
	regionName   = regexp.MustCompile(`state|region|country|province`)
	contactName  = regexp.MustCompile(`email|phone|mobile`)
	scoreName    = regexp.MustCompile(`score|rating|review|star`)
)

// Member is one table of the family with the role it plays.
type Member struct {
	business.Table
	Role string
}

// Family is the main dataset and the tables linked to it, with the columns each role needs.
type Family struct {
	ID      string
	Name    string
	Members []Member
	Tags    []business.RoleTag
	Shop    Shop
	Group   business.Group
	// Nouns and Kinds hold each table's row noun and table kind by dataset id.
	Nouns, Kinds map[string]string
	// Readings are the person's answers to empty-means-none readings, by dataset:column.
	Readings map[string]string
	// Collected are the columns not collected before a date, from the mining result's count by month.
	Collected []business.Collected
	Explained []Explained
	// Labels are the columns that read as outcomes, from the mining result, else found on the profiles.
	Labels []business.Label
}

// Shop names the columns of a store-shaped family; empty names mean the family lacks them.
type Shop struct {
	Orders, Lines, Products, People, Reviews string
	OrderKey, Status, Done, Buyer, OrderedAt string
	DeliveredAt                              string
	Item, Amount, Quantity                   string
	PeopleKey, Person, Region                string
	Category, Photos                         string
	Score                                    string
	// Name is the lines table's own item name column, such as a description, for a shop with no product table.
	Name string `json:",omitempty"`
}

func plain(name string) string {
	return strings.NewReplacer("_", "", " ", "").Replace(strings.ToLower(name))
}

func pick(t business.Table, keep func(c dataset.ColumnProfile) bool) string {
	for i := range t.Columns {
		if !strings.HasSuffix(t.Columns[i].Name, dataset.HashSuffix) && keep(t.Columns[i]) {
			return t.Columns[i].Name
		}
	}
	return ""
}

func named(re *regexp.Regexp) func(c dataset.ColumnProfile) bool {
	return func(c dataset.ColumnProfile) bool { return re.MatchString(plain(c.Name)) }
}

func BuildFamily(g business.Group, tags []business.RoleTag) Family {
	f := Family{ID: g.Main, Name: nameFamily(g), Tags: tags, Group: g, Nouns: map[string]string{}, Kinds: map[string]string{}}
	shopOn := ShopActive(g.Packs)
	if shopOn {
		f.Shop = findShop(g)
	}
	ids := make([]string, 0, len(g.Tables))
	for _, t := range g.Tables {
		ids = append(ids, t.Dataset)
	}
	for _, t := range g.Tables {
		role, shop := classifyTable(t, f.Shop, shopOn)
		f.Members = append(f.Members, Member{Table: t, Role: role})
		f.Kinds[t.Dataset], f.Nouns[t.Dataset] = findKind(t, g.Links), findNoun(t, role, shop, ids)
		if !shop {
			if n := domainNoun(g.Packs, t, ids); n != "" {
				f.Nouns[t.Dataset] = n
			}
		}
	}
	return f
}

// ShopActive says whether the shop pack is one of the active packs; a group built with no packs at all reads as before packs existed.
func ShopActive(active []packs.Pack) bool {
	return len(active) == 0 || slices.ContainsFunc(active, func(p packs.Pack) bool { return p.Name == "shop" })
}

// ShopActive says whether the family reads the shop pack, so shop roles, words and goals apply.
func (f Family) ShopActive() bool { return ShopActive(f.Group.Packs) }

// domainNoun names a row by a domain pack's table role when the table's own name gives no word.
func domainNoun(active []packs.Pack, t business.Table, ids []string) string {
	if nameWord(t.Dataset, ids) != "" {
		return ""
	}
	names := make([]string, 0, len(t.Columns))
	for i := range t.Columns {
		names = append(names, t.Columns[i].Name)
	}
	for ip := range active {
		if p := &active[ip]; p.Domain() {
			if n := p.Noun(names); n != "" {
				return n
			}
		}
	}
	return ""
}

func classifyTable(t business.Table, s Shop, shopOn bool) (role string, shop bool) {
	if !shopOn {
		if t.Time != "" {
			return RoleEvents, false
		}
		return RoleOther, false
	}
	switch t.Dataset {
	case s.Orders:
		return RoleOrders, true
	case s.Lines:
		return RoleLines, true
	case s.Products:
		return RoleProducts, true
	case s.People:
		return RoleCustomers, true
	case s.Reviews:
		return RoleReviews, true
	}
	return classifyByColumns(t), false
}

func classifyByColumns(t business.Table) string {
	single := len(t.Key) == 1
	switch {
	case pick(t, isReviewScore) != "" && !single:
		return RoleReviews
	case single && personName.MatchString(plain(t.Key[0])):
		return RoleCustomers
	case single && itemName.MatchString(plain(t.Key[0])) && t.Time != "":
		return RoleLines
	case single && itemName.MatchString(plain(t.Key[0])):
		return RoleProducts
	case itemColumn(t) != "":
		return RoleLines
	case single && pick(t, named(statusName)) != "" && t.Time != "":
		return RoleOrders
	case t.Time != "":
		return RoleEvents
	}
	return RoleOther
}

func isReviewScore(c dataset.ColumnProfile) bool {
	return business.IsScore(c) && scoreName.MatchString(plain(c.Name))
}

func itemColumn(t business.Table) string {
	return pick(t, func(c dataset.ColumnProfile) bool {
		return itemName.MatchString(plain(c.Name)) && (len(t.Key) != 1 || t.Key[0] != c.Name) && c.DistinctCount >= business.MinSupport
	})
}

func nameFamily(g business.Group) string {
	ids := make([]string, 0, len(g.Tables))
	for _, t := range g.Tables {
		ids = append(ids, t.Dataset)
	}
	return NameFamily(g.Main, ids)
}

// Placement is the family a table belongs to.
type Placement struct{ Main, Name string }

// TableRole is what a table holds that makes it a family's main table: a time column, an outcome label and its columns.
type TableRole struct {
	Time, Label bool
	Columns     []string
}

// PlaceTables groups the linked tables into families, each table in one, whatever order they came in: the tables
// linked to each other, directly or through another table, form one family. Its main table is the one a person or
// a program named most, then the one that plays the main role, then the one with the most links.
func PlaceTables(linked map[string][]string, explicit map[string]int, roles map[string]TableRole) map[string]Placement {
	out := map[string]Placement{}
	for _, ids := range components(linked) {
		if len(ids) < 2 {
			continue
		}
		score := func(id string) int { return roleScore(id, ids, roles) }
		main := slices.MinFunc(ids, func(a, b string) int {
			return cmp.Or(cmp.Compare(explicit[b], explicit[a]), cmp.Compare(score(b), score(a)), cmp.Compare(len(linked[b]), len(linked[a])), cmp.Compare(a, b))
		})
		p := Placement{Main: main, Name: NameFamily(main, append([]string{main}, slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == main })...))}
		for _, id := range ids {
			out[id] = p
		}
	}
	return out
}

// components are the sets of tables joined by links in either direction, each sorted.
func components(linked map[string][]string) [][]string {
	parent := map[string]string{}
	var find func(string) string
	find = func(id string) string {
		if _, ok := parent[id]; !ok {
			parent[id] = id
		}
		if parent[id] != id {
			parent[id] = find(parent[id])
		}
		return parent[id]
	}
	for a, ids := range linked {
		find(a)
		for _, b := range ids {
			if ra, rb := find(a), find(b); ra != rb {
				parent[max(ra, rb)] = min(ra, rb)
			}
		}
	}
	groups := map[string][]string{}
	for id := range parent {
		groups[find(id)] = append(groups[find(id)], id)
	}
	out := make([][]string, 0, len(groups))
	for _, ids := range groups {
		slices.Sort(ids)
		out = append(out, ids)
	}
	slices.SortFunc(out, func(a, b []string) int { return cmp.Compare(a[0], b[0]) })
	return out
}

// roleScore ranks a table as a family's main table: a table with time that holds the outcome, or whose own rows the
// other tables of the family point at, as orders for order lines and subscribers for sessions. A lookup with no time,
// such as products or plans, never leads, and a family with no such table keeps its order by links.
func roleScore(id string, family []string, roles map[string]TableRole) int {
	r, ok := roles[id]
	if !ok || !r.Time {
		return 0
	}
	score := 0
	if r.Label {
		score += 4
	}
	if pointedAt(id, family, roles) {
		score += 2
	}
	return score
}

// pointedAt is whether another table of the family names this table's rows: by the column that names them, as
// order_id names olist_orders, or, for a table keyed by a plain pk, by its stem, as account_id and
// fk_account_account_id name fin_account.
func pointedAt(id string, family []string, roles map[string]TableRole) bool {
	cols := roles[id].Columns
	own := ownColumn(id, cols)
	stem := business.OwnStem(id)
	plainKey := own == "" && slices.Contains(cols, "pk") && stem != ""
	return slices.ContainsFunc(family, func(o string) bool {
		if o == id {
			return false
		}
		return slices.ContainsFunc(roles[o].Columns, func(c string) bool {
			return own != "" && c == own || plainKey && (c == stem+"_id" || strings.HasPrefix(c, "fk_"+stem+"_"))
		})
	})
}

// ownColumn is the column that names the table's own rows, such as order_id in olist_orders.
func ownColumn(id string, cols []string) string {
	if k := business.OwnKey(id, cols); len(k) == 1 && len(cols) > 1 {
		return k[0]
	}
	return ""
}

func NameFamily(main string, ids []string) string {
	prefix := commonPrefix(ids)
	if i := strings.LastIndex(prefix, "_"); len(ids) > 1 && i > 0 {
		prefix = prefix[:i]
	} else {
		prefix = main
	}
	words := strings.Fields(strings.ReplaceAll(prefix, "_", " "))
	for i, w := range words {
		switch {
		case displayWords[w] != "":
			words[i] = displayWords[w]
		case i == 0:
			words[i] = strings.ToUpper(w[:1]) + w[1:]
		}
	}
	return strings.Join(words, " ")
}

// displayWords are the names and abbreviations a family name keeps in their own case; every other word after the
// first stays lower case, so ibm_telco_churn reads "IBM telco churn".
var displayWords = map[string]string{"paysim": "PaySim", "id": "ID", "csv": "CSV", "uci": "UCI", "nyc": "NYC", "ibm": "IBM",
	"hdfs": "HDFS", "tlc": "TLC", "fhv": "FHV", "noaa": "NOAA"}

func commonPrefix(ids []string) string {
	if len(ids) == 0 {
		return ""
	}
	prefix := ids[0]
	for _, id := range ids[1:] {
		for !strings.HasPrefix(id, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	return prefix
}

func (f Family) Member(role string) (Member, bool) {
	i := slices.IndexFunc(f.Members, func(m Member) bool { return m.Role == role })
	if i < 0 {
		return Member{}, false
	}
	return f.Members[i], true
}

func (f Family) Table(id string) business.Table { return f.member(id).Table }

func (f Family) member(id string) Member {
	for _, m := range f.Members {
		if m.Dataset == id {
			return m
		}
	}
	return Member{}
}

func (f Family) Versions() map[string]int {
	out := map[string]int{}
	for _, m := range f.Members {
		out[m.Dataset] = m.Version
	}
	return out
}

// Noun is the row noun of one table of the family, "row" when the table is not in it.
func (f Family) Noun(id string) string { return cmp.Or(f.Nouns[id], "row") }
