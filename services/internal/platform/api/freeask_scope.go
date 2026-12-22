package api

import (
	"context"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
	"github.com/quannh0308/ceap/services/internal/understand/business"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

// cubeTable is the story member's cube with its keys in words and the values code knows for them.
func cubeTable(f home.Family, p *cube.Plan, t *business.Table, base *askceap.Table) askceap.Table {
	out := askceap.Table{Name: cube.Table(p.Dataset), Dataset: p.Dataset, Version: p.Version, Cube: true, Shape: p.Shape, Noun: f.Nouns[p.Dataset],
		Measures: append([]string{}, p.Measures...), ByValue: append([]string{}, p.ByValue...), Units: map[string]string{}, Rows: p.Rows, Amount: p.Amount, Distance: p.Distance}
	for _, m := range p.Measures {
		if u := base.Units[m]; u != "" {
			out.Units[m] = u
		}
		if u := unitOf(t, m); u != "" {
			out.Units[m] = u
		}
		if out.Units[m] == "" && p.Shape == cube.ShapeTrip && tripMoney(m) {
			out.Units[m] = "USD"
		}
	}
	if p.Shape == cube.ShapeTrip && !strings.Contains(strings.Join(p.Measures, ","), "_duration") {
		out.Measures = append(out.Measures, "_duration")
		out.Units["_duration"] = "seconds"
	}
	out.Time = p.Time
	out.PeopleFree = base.PeopleFree
	out.Keys = cubeKeyColumns(p, base)
	out.Derived = askceap.DerivedFor(&out)
	out.Columns = cubeKeys(p, base)
	if p.Outcome != "" {
		out.Counts = append(out.Counts, "outcome")
		out.Outcome = askceap.LabelWords(p.Outcome)
	}
	if p.Card != "" {
		out.Counts = append(out.Counts, "card", "cash")
	}
	return out
}

var logTextName = regexp.MustCompile(`(?i)(event|message|msg|template|content)`)

// cubeKeyColumns are the base columns the cube's keys hold. A log cube whose template key holds ids, such as t29, also
// names the base column with the template's words, such as event_type.
func cubeKeyColumns(p *cube.Plan, base *askceap.Table) map[string]string {
	switch p.Shape {
	case cube.ShapeTrip:
		return map[string]string{"place": p.Place}
	case cube.ShapeTransaction:
		return map[string]string{"kind": p.Type}
	case cube.ShapeLog:
		keys := map[string]string{"kind": p.Level, "band": p.Template, "extra": p.Source}
		for _, c := range base.Columns {
			if c.Name != p.Template && !c.Hidden && !c.Number() && !c.Time && logTextName.MatchString(c.Name) && !strings.HasSuffix(strings.ToLower(c.Name), "id") {
				keys["text"] = c.Name
				break
			}
		}
		return keys
	}
	return nil
}

func cubeKeys(p *cube.Plan, base *askceap.Table) []askceap.Column {
	valuesOf := func(col string) []string {
		if c, ok := base.Column(col); ok {
			return c.Values
		}
		return nil
	}
	kind := askceap.Column{Name: "kind", Type: "string", Words: "column", Values: append([]string{}, p.ByValue...)}
	band := askceap.Column{Name: "band", Type: "string", Words: "value"}
	extra := askceap.Column{Name: "extra", Type: "string", Words: "extra"}
	place := askceap.Column{Name: "place", Type: "string", Words: "place (" + p.Place + ")"}
	switch p.Shape {
	case cube.ShapeTrip:
		extra.Words, extra.Values = "day or night", []string{"day", "night", "other"}
		place.Words = "pickup zone id (" + p.Place + ")"
	case cube.ShapeTransaction:
		kind.Words, kind.Values = keyWords(p.Type), append(valuesOf(p.Type), p.ByValue...)
		band.Words = "amount band"
	case cube.ShapeLog:
		kind.Words, kind.Values = keyWords(p.Level), append(valuesOf(p.Level), p.ByValue...)
		band.Words, extra.Words = "template", "source"
	case cube.ShapeSnapshot:
		kind.Values = append(kind.Values, p.Segments...)
		extra.Words = "tenure band"
	}
	return []askceap.Column{
		{Name: "month", Type: "string", Words: "month"}, {Name: "day", Type: "string", Words: "day"}, {Name: "hour", Type: "int", Words: "hour of day"},
		{Name: "day_type", Type: "string", Words: "weekday or weekend", Values: []string{"weekday", "weekend"}}, place, kind, band, extra,
	}
}

// keyWords names a cube key by the column it holds; on the by_value grain the read-as line names it "column" instead.
func keyWords(column string) string {
	if column == "" {
		return "column"
	}
	return strings.ReplaceAll(column, "_", " ")
}

// tripMoney says whether a trip measure is money: TLC taxi fares, tips, tolls, taxes and surcharges are in USD.
func tripMoney(m string) bool {
	for _, w := range []string{"amount", "fare", "tip", "toll", "tax", "surcharge", "fee", "extra"} {
		if strings.Contains(m, w) {
			return true
		}
	}
	return false
}

// addLookups adds the loaded zone lookup; weather and holidays are not joinable from a free ask yet.
func (s *Server) addLookups(ctx context.Context, enriched map[string]cube.Enriched, sc *askceap.Scope) {
	e, ok := enriched[cube.SourceZones]
	if !ok || !e.Ready() || e.Dataset == "" {
		return
	}
	l := askceap.Lookup{Name: askceap.JoinZones, Dataset: e.Dataset, Version: e.Version, On: "place", Key: `CAST(CAST("location_id" AS bigint) AS varchar)`}
	t, err := business.LoadVersion(ctx, s.cubeSources(), e.Dataset, e.Version)
	if err != nil {
		return
	}
	for i := range t.Columns {
		c := &t.Columns[i]
		if c.Name == "location_id" || strings.HasPrefix(c.Name, "_") {
			continue
		}
		l.Columns = append(l.Columns, askceap.Column{Name: c.Name, Type: c.Type, Distinct: c.DistinctCount, Values: knownValues(c), Words: "pickup " + strings.ReplaceAll(c.Name, "_", " ")})
	}
	sc.Lookups = append(sc.Lookups, l)
	linkZones(sc, &l)
}

var locationColumn = regexp.MustCompile(`(?i)^(.*?)_?location_?id$`)

// zoneEnds name the end of a ride a location column holds by its prefix: pu_location_id is the pickup zone.
var zoneEnds = map[string]string{"pu": "pickup", "do": "dropoff"}

// linkZones lets a base trip table read the zone of each location column the cube does not key, such as the dropoff
// zone: the cube's place is the pickup zone only, so a ride that ended at a named zone needs the base table.
func linkZones(sc *askceap.Scope, zones *askceap.Lookup) {
	keyed := map[string]string{}
	for i := range sc.Tables {
		if t := &sc.Tables[i]; t.Cube {
			keyed[t.Dataset] = t.Keys["place"]
		}
	}
	for i := range sc.Tables {
		t := &sc.Tables[i]
		if t.Cube {
			continue
		}
		for _, c := range slices.Clone(t.Columns) {
			m := locationColumn.FindStringSubmatch(c.Name)
			end := zoneEnds[strings.ReplaceAll(strings.ToLower(locationPrefix(m)), "_", "")]
			if m == nil || end == "" || c.Name == keyed[t.Dataset] || c.Hidden {
				continue
			}
			link := askceap.Lookup{Name: end + " zones", Dataset: zones.Dataset, Version: zones.Version, On: c.Name, Key: `CAST("location_id" AS bigint)`, Prefix: end + "_"}
			for _, zc := range zones.Columns {
				col := zc
				col.Name, col.Words = end+"_"+zc.Name, end+" "+strings.ReplaceAll(zc.Name, "_", " ")
				link.Columns = append(link.Columns, col)
			}
			t.Links = append(t.Links, link)
			t.Columns = append(t.Columns, link.Columns...)
		}
	}
}

func locationPrefix(m []string) string {
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

// storedQuestions are the family's ranked 46 questions with their stored answers, read from the stored blob only.
func (s *Server) storedQuestions(ctx context.Context, f home.Family, p cube.Plan, hasCube bool) ([]askceap.StoredQuestion, error) {
	if !hasCube {
		return nil, nil
	}
	picked, err := s.readRole(ctx, f.ID)
	if err != nil {
		return nil, err
	}
	role, _ := cube.PickRole(p.Shape, picked, cube.RolesOf(p, isShop(f)))
	var qs *cube.Questions
	pk, sk := askedKey(p, role.ID)
	if err := readBlobInto(ctx, s, pk, sk, &qs); err != nil || qs == nil {
		return nil, err
	}
	out := make([]askceap.StoredQuestion, 0, len(qs.Asked))
	for i := range qs.Asked {
		a := &qs.Asked[i]
		if a.Answer.Text == "" {
			continue
		}
		q := askceap.StoredQuestion{ID: a.Question.ID, Text: a.Question.Text, Strength: a.Answer.Strength, Text46: a.Answer.Text, Numbers: a.Answer.Numbers, SQL: a.Answer.SQL}
		if t := a.Question.Test; t != nil {
			q.Test = fmt.Sprintf("%s, %s, for %s", t.Unit, t.Size, t.Duration)
		}
		out = append(out, q)
	}
	return out, nil
}

// linkShop gives a store family's tables what a free ask needs to count them as people count them: the people table
// counts unique people, an order line borrows its order's purchase time, the time the line was sold, and its
// product's category, so order lines by category count lines, not products.
func linkShop(f home.Family, base *askceap.Table, allowed []string) {
	sh := f.Shop
	if sh.People == base.Dataset && sh.Person != "" {
		base.People = sh.Person
		base.PeopleFree = false
	}
	if sh.Lines != base.Dataset {
		return
	}
	linkOrderTime(f, base, allowed)
	linkCategory(f, base, allowed)
}

func linkOrderTime(f home.Family, base *askceap.Table, allowed []string) {
	sh := f.Shop
	if sh.Orders == "" || sh.Orders == sh.Lines || sh.OrderKey == "" || sh.OrderedAt == "" || !slices.Contains(allowed, sh.Orders) {
		return
	}
	if _, own := base.Column(sh.OrderedAt); own {
		return
	}
	if _, keyed := base.Column(sh.OrderKey); !keyed {
		return
	}
	orders := f.Table(sh.Orders)
	at, ok := orders.Column(sh.OrderedAt)
	if !ok || !business.IsTime(at) {
		return
	}
	base.PeopleFree = base.PeopleFree && !holdsPeople(&orders)
	col := askceap.Column{Name: sh.OrderedAt, Type: at.Type, Time: true, Words: "order " + strings.ReplaceAll(strings.TrimPrefix(sh.OrderedAt, "order_"), "_", " ")}
	base.Links = append(base.Links, askceap.Lookup{Name: "orders", Dataset: sh.Orders, Version: orders.Version, On: sh.OrderKey, Key: `"` + sh.OrderKey + `"`, Columns: []askceap.Column{col}})
	base.Columns = append(base.Columns, col)
}

func linkCategory(f home.Family, base *askceap.Table, allowed []string) {
	sh := f.Shop
	if sh.Products == "" || sh.Products == sh.Lines || sh.Item == "" || sh.Category == "" || !slices.Contains(allowed, sh.Products) {
		return
	}
	if _, own := base.Column(sh.Category); own {
		return
	}
	if _, keyed := base.Column(sh.Item); !keyed {
		return
	}
	products := f.Table(sh.Products)
	cat, ok := products.Column(sh.Category)
	if !ok {
		return
	}
	base.PeopleFree = base.PeopleFree && !holdsPeople(&products)
	col := askceap.Column{Name: sh.Category, Type: cat.Type, Distinct: cat.DistinctCount, Values: knownValues(&cat),
		Words: "product " + strings.ReplaceAll(strings.TrimPrefix(sh.Category, "product_"), "_", " ")}
	base.Links = append(base.Links, askceap.Lookup{Name: "products", Dataset: sh.Products, Version: products.Version, On: sh.Item, Key: `"` + sh.Item + `"`, Columns: []askceap.Column{col}})
	base.Columns = append(base.Columns, col)
}
