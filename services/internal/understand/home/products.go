package home

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

var ErrBadProductRows = errors.New("bad product rows")

var sortColumns = map[string]string{
	"units": "units DESC", "revenue": "revenue DESC", "reviews": "reviews DESC", "score": "score DESC",
	"no_review": "no_review_buyers DESC", "completeness": "completeness ASC",
}

type ProductQuery struct {
	Sort, Filter, Search string
	Limit, Offset        int
	Named                bool
}

type ProductRow struct {
	Product, Category, Name                       string
	Units, Orders, Buyers, Reviews, NoReviewBuyer int64
	Revenue, Score                                *float64
	Photos                                        *int
	Completeness                                  float64
	Flags                                         []string
	Risk                                          *float64
}

func ProductsSQL(table, riskTable string, pq ProductQuery) (sql string, params []string) {
	order, ok := sortColumns[pq.Sort]
	if !ok {
		order = sortColumns["units"]
	}
	var where []string
	if pq.Filter != "" && pq.Filter != "all" {
		where = append(where, "contains(flags, '"+strings.ReplaceAll(pq.Filter, "'", "")+"')")
	}
	if pq.Search != "" {
		like := "'%" + strings.ReplaceAll(strings.ToLower(pq.Search), "'", "''") + "%'"
		where = append(where, "(lower(product) LIKE ? OR lower(coalesce(category, '')) LIKE ?"+pickNamed(pq, " OR lower(coalesce(name, '')) LIKE ?", "")+")")
		params = append(params, like, like)
		if pq.Named {
			params = append(params, like)
		}
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	return fmt.Sprintf(`SELECT product, coalesce(category, ''), units, orders, buyers, CAST(revenue AS varchar), reviews, CAST(score AS varchar), `+
		`no_review_buyers, CAST(photos AS varchar), completeness, array_join(flags, ','), count(*) OVER (), CAST(risk AS varchar), %s FROM %s%s `+
		`ORDER BY %s NULLS LAST, product OFFSET %d LIMIT %d`, pickNamed(pq, "coalesce(name, '')", "''"), joinRisk(table, riskTable), clause, order, pq.Offset, pq.Limit), params
}

func pickNamed(pq ProductQuery, yes, no string) string {
	if pq.Named {
		return yes
	}
	return no
}

func joinRisk(table, riskTable string) string {
	if riskTable == "" {
		return "(SELECT *, CAST(NULL AS double) AS risk FROM " + q(table) + ")"
	}
	return "(SELECT p.*, k.risk FROM " + q(table) + " p LEFT JOIN " + q(riskTable) + " k ON k.product = p.product)"
}

func ReadProducts(rows [][]string) ([]ProductRow, int64, error) {
	out := make([]ProductRow, 0, len(rows))
	var total int64
	for _, r := range rows {
		if len(r) < 13 {
			return nil, 0, ErrBadProductRows
		}
		n, err := parseCounts([]string{r[2], r[3], r[4], r[6], r[8], r[12]})
		if err != nil {
			return nil, 0, fmt.Errorf("%w: %w", ErrBadProductRows, err)
		}
		p := ProductRow{Product: r[0], Category: r[1], Units: n[0], Orders: n[1], Buyers: n[2], Reviews: n[3], NoReviewBuyer: n[4]}
		p.Revenue, p.Score = parseFloat(r[5]), parseFloat(r[7])
		if v, err := strconv.Atoi(r[9]); err == nil {
			p.Photos = &v
		}
		if c := parseFloat(r[10]); c != nil {
			p.Completeness = *c
		}
		p.Flags = []string{}
		if r[11] != "" {
			p.Flags = strings.Split(r[11], ",")
		}
		if len(r) > 13 {
			p.Risk = parseFloat(r[13])
		}
		if len(r) > 14 {
			p.Name = r[14]
		}
		out, total = append(out, p), n[5]
	}
	return out, total, nil
}

func parseFloat(s string) *float64 {
	v, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return nil
	}
	return &v
}

// NextFor returns the action that would help a product most, or false when none applies.
func NextFor(p ProductRow) (label, actionID string, ok bool) {
	for _, f := range p.Flags {
		switch {
		case f == "no_review" && p.NoReviewBuyer > 0:
			return "Ask its buyers for a review", ActionReviews, true
		case f == "few_photos" && p.Buyers > 0:
			return "Ask its buyers for photos", ActionPhotos, true
		case f == "low_score" && p.Buyers > 0:
			return "Ask its buyers what went wrong", ActionQuestions, true
		}
	}
	return "", "", false
}
