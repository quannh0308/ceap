package business

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

var (
	statusName = regexp.MustCompile(`status|state`)
	scoreName  = regexp.MustCompile(`score|rating|star|review|grade|rank`)
	itemName   = regexp.MustCompile(`product|item|stock|sku|article`)
	doneValue  = regexp.MustCompile(`(?i)deliver|complet|fulfil`)
	deliverAt  = regexp.MustCompile(`deliver`)
	notArrival = regexp.MustCompile(`estimat|carrier|limit|promis`)
)

const TargetRows = 10

// ReviewRoles names the tables and columns a review-targeting fact reads.
type ReviewRoles struct {
	Orders, Reviews, Lines Table
	People                 *Table
	Key, Status, Done      string
	Person, Owner, Item    string
	At                     string
	Model                  *Model
}

func pickColumn(t Table, keep func(c dataset.ColumnProfile) bool) string {
	for ic := range t.Columns {
		if keep(t.Columns[ic]) {
			return t.Columns[ic].Name
		}
	}
	return ""
}

func doneOf(c dataset.ColumnProfile) string {
	for _, v := range c.TopValues {
		if doneValue.MatchString(v.Value) {
			return v.Value
		}
	}
	if len(c.TopValues) > 0 {
		return c.TopValues[0].Value
	}
	return ""
}

func orderRoles(t Table) (ReviewRoles, bool) {
	if len(t.Key) != 1 {
		return ReviewRoles{}, false
	}
	r := ReviewRoles{Orders: t, Key: t.Key[0]}
	r.Status = pickColumn(t, func(c dataset.ColumnProfile) bool {
		return statusName.MatchString(plain(c.Name)) && c.DistinctCount >= 2 && c.DistinctCount <= 30
	})
	r.Person = pickColumn(t, func(c dataset.ColumnProfile) bool { return personName.MatchString(plain(c.Name)) && !isKey(t, c.Name) })
	r.At = pickColumn(t, func(c dataset.ColumnProfile) bool {
		return IsTime(c) && deliverAt.MatchString(plain(c.Name)) && !notArrival.MatchString(plain(c.Name))
	})
	if r.At == "" {
		r.At = t.Time
	}
	if c, ok := t.Column(r.Status); ok {
		r.Done = doneOf(c)
	}
	return r, r.Status != "" && r.Person != "" && r.At != "" && r.Done != ""
}

func (r *ReviewRoles) fill(g Group) bool {
	for _, t := range g.Tables {
		_, hasKey := t.Column(r.Key)
		if t.Dataset == r.Orders.Dataset || !hasKey {
			continue
		}
		if r.Reviews.Dataset == "" && pickColumn(t, IsScore) != "" {
			r.Reviews = t
			continue
		}
		if item := pickColumn(t, func(c dataset.ColumnProfile) bool { return isItem(t, c) }); r.Item == "" && item != "" {
			r.Lines, r.Item = t, item
		}
	}
	return r.Reviews.Dataset != "" && r.Item != ""
}

func (r *ReviewRoles) resolvePeople(g Group) {
	r.Owner = "o." + Quote(r.Person)
	for i, t := range g.Tables {
		if len(t.Key) != 1 || t.Key[0] != r.Person {
			continue
		}
		if other := pickColumn(t, func(c dataset.ColumnProfile) bool { return personName.MatchString(plain(c.Name)) && c.Name != r.Person }); other != "" {
			r.People, r.Owner = &g.Tables[i], "u."+Quote(other)
			return
		}
	}
}

func isItem(t Table, c dataset.ColumnProfile) bool {
	return itemName.MatchString(plain(c.Name)) && !isKey(t, c.Name) && c.DistinctCount >= MinSupport
}

func FindReviewRoles(g Group) (ReviewRoles, bool) {
	for _, t := range g.Tables {
		r, ok := orderRoles(t)
		if ok && r.fill(g) {
			r.resolvePeople(g)
			r.Model = g.Model
			return r, true
		}
	}
	return ReviewRoles{}, false
}

func (r ReviewRoles) peopleJoin() string {
	if r.People == nil {
		return ""
	}
	return fmt.Sprintf(" JOIN %s u ON u.%s = o.%s", Pin(*r.People), Quote(r.Person), Quote(r.Person))
}

func (r ReviewRoles) scoreParts() (cte, join, order string) {
	if r.Model == nil {
		return "", "", ""
	}
	cte = fmt.Sprintf("sc AS (SELECT subject, max(score) score FROM %s WHERE model_version = %d GROUP BY 1), ", r.Model.scoresTable(), r.Model.Version)
	return cte, fmt.Sprintf(" LEFT JOIN sc ON sc.subject = CAST(o.%s AS varchar)", Quote(r.Key)), "own.score DESC NULLS LAST, "
}

func TargetSQL(r ReviewRoles) string {
	k, item, pj := Quote(r.Key), Quote(r.Item), r.peopleJoin()
	scCTE, scJoin, scOrder := r.scoreParts()
	score := "CAST(NULL AS double)"
	if r.Model != nil {
		score = "max(sc.score)"
	}
	return fmt.Sprintf(`WITH o AS %s, l AS %s, r AS (SELECT DISTINCT %s FROM %s WHERE %s IS NOT NULL), %s`+
		`sales AS (SELECT %s item, count(*) n FROM l GROUP BY 1), `+
		`open AS (SELECT l.%s item FROM l LEFT JOIN r ON r.%s = l.%s GROUP BY 1 HAVING count(r.%s) = 0), `+
		`own AS (SELECT l.%s item, %s person, max(%s) delivered, %s score FROM l JOIN open ON open.item = l.%s JOIN o ON o.%s = l.%s%s%s `+
		`LEFT JOIN r ON r.%s = o.%s WHERE o.%s = '%s' AND r.%s IS NULL GROUP BY 1, 2), `+
		`past AS (SELECT %s person, count(*) reviews FROM o%s JOIN r ON r.%s = o.%s GROUP BY 1) `+
		`SELECT own.item, CAST(own.person AS varchar), s.n, CAST(own.delivered AS varchar), coalesce(p.reviews, 0), `+
		`(SELECT count(*) FROM open), (SELECT count(DISTINCT person) FROM own), (SELECT count(DISTINCT item) FROM own), `+
		`(SELECT count(DISTINCT own.person) FROM own JOIN past ON past.person = own.person), `+
		`(SELECT count(DISTINCT person) FROM own WHERE score IS NOT NULL) `+
		`FROM own JOIN sales s ON s.item = own.item LEFT JOIN past p ON p.person = own.person `+
		`ORDER BY s.n DESC, %sown.delivered DESC, coalesce(p.reviews, 0) DESC, own.item LIMIT %d`,
		Pin(r.Orders), Pin(r.Lines), k, Pin(r.Reviews), k, scCTE,
		item, item, k, k, k,
		item, r.Owner, ts("o."+Quote(r.At)), score, item, k, k, pj, scJoin,
		k, k, Quote(r.Status), strings.ReplaceAll(r.Done, "'", "''"), k,
		r.Owner, pj, k, k, scOrder, TargetRows)
}

func TargetProbes(g Group) []Probe {
	r, ok := FindReviewRoles(g)
	if !ok {
		return nil
	}
	sql := TargetSQL(r)
	return []Probe{{SQL: sql, Facts: func(rows [][]string) []Fact { return targetFacts(r, sql, rows) }}}
}

func targetFacts(r ReviewRoles, sql string, rows [][]string) []Fact {
	if len(rows) == 0 || len(rows[0]) < 9 {
		return nil
	}
	v, err := parseInts(rows[0][5:9], 4)
	if err != nil || v[0] == 0 || v[1] == 0 {
		return nil
	}
	var bars []Bar
	for _, row := range rows {
		n, _ := strconv.ParseFloat(row[2], 64)
		bars = append(bars, Bar{Label: clip(row[0]), Value: n})
	}
	item, done := words(r.Item), strings.ToLower(r.Done)
	return []Fact{{
		Kind: "target", Dataset: r.Orders.Dataset + " with " + r.Lines.Dataset + " and " + r.Reviews.Dataset, Columns: []string{r.Item, r.Person, r.Key},
		Question: fmt.Sprintf("Who could review the %s %s values that have no review yet?", count(v[0]), item),
		Finding: fmt.Sprintf("%s %s values have no review; %s people own %s of them in %s orders with no review, and %s of these people reviewed before. %s",
			count(v[0]), item, count(v[1]), count(v[2]), done, count(v[3]), r.rankWords(scoredOf(rows[0]))),
		Score: 2 + math.Log10(float64(v[1])), Support: v[1], SQL: sql, Chart: bars, Action: "program",
		Next: Next{Kind: NextProgram, Label: "Ask these people for reviews, in this order", Template: "review-request", Spec: TargetSpec(r), Gaps: TargetGaps(r)},
	}}
}

func scoredOf(row []string) int64 {
	if len(row) < 10 {
		return 0
	}
	n, _ := strconv.ParseInt(row[9], 10, 64)
	return n
}

func (r ReviewRoles) rankWords(scored int64) string {
	rule := fmt.Sprintf("Ranked by sales, then the most recent %s, then past reviews", words(r.At))
	switch {
	case r.Model == nil:
		return rule + "; there is no trained response model yet, so the order is by rule."
	case scored == 0:
		return fmt.Sprintf("%s; the %s v%d champion has scored none of these people yet, so the order is by rule.", rule, r.Model.Name, r.Model.Version)
	}
	return fmt.Sprintf("Ranked by sales, then the %s v%d score (%s of these people are scored), then the most recent %s, then past reviews.",
		r.Model.Name, r.Model.Version, count(scored), words(r.At))
}

func (r ReviewRoles) rankBlock() string {
	if r.Model == nil {
		return ""
	}
	return fmt.Sprintf("rank:\n  model: %s\n  label: answered\n  serving: batch\n", r.Model.Name)
}

func TargetSpec(r ReviewRoles) string {
	joins := fmt.Sprintf("  lines: %s\n  reviews: %s\n", r.Lines.Dataset, r.Reviews.Dataset)
	if r.People != nil {
		joins += fmt.Sprintf("  people: %s\n", r.People.Dataset)
	}
	return fmt.Sprintf("program: %s-review-targeting\ndataset: %s\njoins:\n%sgaps: gaps.sql\nsubject: %s\n"+
		"eligibility:\n  cooldown_days: 30\nactions:\n  - kind: ask\n    who: customer\n    channel: email\n"+
		"choose: best_value_minus_cost\narbitration:\n  priority: 30\n  budget:\n    asks_per_person_per_day: 1\n"+
		"holdout: 0.10\nsuccess: answered\n%s", strings.ReplaceAll(r.Orders.Dataset, "_", "-"), r.Orders.Dataset, joins, r.Key, r.rankBlock())
}

func TargetGaps(r ReviewRoles) string {
	k, item := Quote(r.Key), Quote(r.Item)
	people, owner := "", r.Owner
	if r.People != nil {
		people = fmt.Sprintf("JOIN {{dataset:people}} u ON u.%s = o.%s\n", Quote(r.Person), Quote(r.Person))
	}
	return fmt.Sprintf("WITH open AS (\n  SELECT l.%s item, count(*) sales FROM {{dataset:lines}} l\n  LEFT JOIN {{dataset:reviews}} r ON r.%s = l.%s\n  GROUP BY 1 HAVING count(r.%s) = 0\n)\n"+
		"SELECT o.%s AS subject, 'review' AS field,\n  'item ' || l.%s || ' has no review; sold ' || CAST(open.sales AS varchar) || ' times' AS detail,\n"+
		"  rank() OVER (ORDER BY open.sales DESC, %s DESC) AS need_rank, %s AS person\n"+
		"FROM {{dataset}} o\nJOIN {{dataset:lines}} l ON l.%s = o.%s\nJOIN open ON open.item = l.%s\n%s"+
		"LEFT JOIN {{dataset:reviews}} r ON r.%s = o.%s\nWHERE o.%s = '%s' AND r.%s IS NULL\n",
		item, k, k, k, k, item, ts("o."+Quote(r.At)), owner, k, k, item, people, k, k, Quote(r.Status), strings.ReplaceAll(r.Done, "'", "''"), k)
}
