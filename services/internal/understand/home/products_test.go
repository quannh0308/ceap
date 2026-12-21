package home

import (
	"errors"
	"strings"
	"testing"
)

func TestProductsSQLFiltersSearchesAndPages(t *testing.T) {
	sql, params := ProductsSQL("rollup_x_product", "", ProductQuery{Sort: "no_review", Filter: "no_review", Search: "Be'd", Limit: 50, Offset: 100})
	for _, want := range []string{`FROM (SELECT *, CAST(NULL AS double) AS risk FROM "rollup_x_product") WHERE contains(flags, 'no_review') AND (lower(product) LIKE ?`, "ORDER BY no_review_buyers DESC NULLS LAST, product OFFSET 100 LIMIT 50"} {
		if !strings.Contains(sql, want) {
			t.Fatalf("missing %s in %s", want, sql)
		}
	}
	if len(params) != 2 || params[0] != "'%be''d%'" {
		t.Fatalf("params %v", params)
	}
	sql, params = ProductsSQL("t", "risk_x_product", ProductQuery{Sort: "bogus", Filter: "all", Limit: 1})
	if !strings.Contains(sql, `LEFT JOIN "risk_x_product" k ON k.product = p.product`) {
		t.Fatalf("risk join %s", sql)
	}
	if strings.Contains(sql, "WHERE") || !strings.Contains(sql, "ORDER BY units DESC") || params != nil {
		t.Fatalf("default %s", sql)
	}
}

func TestReadProductsParsesRowsAndTotal(t *testing.T) {
	rows := [][]string{
		{"p1", "bed", "5", "4", "3", "120.5", "0", "", "2", "1", "0.5", "no_review,few_photos,incomplete", "162"},
		{"p2", "", "1", "1", "1", "", "6", "2.5", "0", "", "1.0", "", "162", "0.31"},
	}
	got, total, err := ReadProducts(rows)
	if err != nil || total != 162 || len(got) != 2 {
		t.Fatalf("got %+v total %d err %v", got, total, err)
	}
	p := got[0]
	if p.Units != 5 || p.Orders != 4 || p.Buyers != 3 || *p.Revenue != 120.5 || p.Score != nil || p.NoReviewBuyer != 2 || *p.Photos != 1 || p.Completeness != 0.5 || len(p.Flags) != 3 {
		t.Fatalf("row %+v", p)
	}
	if p.Risk != nil || *got[1].Risk != 0.31 {
		t.Fatalf("risk %+v %+v", p.Risk, got[1].Risk)
	}
	if got[1].Photos != nil || got[1].Revenue != nil || *got[1].Score != 2.5 || len(got[1].Flags) != 0 {
		t.Fatalf("row %+v", got[1])
	}
	if _, _, err := ReadProducts([][]string{{"p"}}); !errors.Is(err, ErrBadProductRows) {
		t.Fatal(err)
	}
	if _, _, err := ReadProducts([][]string{{"p", "", "x", "1", "1", "", "1", "", "1", "", "1", "", "1"}}); !errors.Is(err, ErrBadProductRows) {
		t.Fatal(err)
	}
}

func TestNextForPicksTheMostHelpfulAction(t *testing.T) {
	tests := []struct {
		name string
		row  ProductRow
		want string
	}{
		{"no review with buyers", ProductRow{Flags: []string{"no_review"}, NoReviewBuyer: 2, Buyers: 2}, ActionReviews},
		{"no review without buyers falls to photos", ProductRow{Flags: []string{"no_review", "few_photos"}, Buyers: 1}, ActionPhotos},
		{"low score", ProductRow{Flags: []string{"low_score"}, Buyers: 9}, ActionQuestions},
		{"nothing", ProductRow{Flags: []string{"incomplete"}, Buyers: 9}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, id, ok := NextFor(tt.row)
			if id != tt.want || ok != (tt.want != "") {
				t.Fatalf("got %s %v", id, ok)
			}
		})
	}
}

func TestANamedRollupReadsAndSearchesTheItemName(t *testing.T) {
	sql, params := ProductsSQL("rollup_x_product", "", ProductQuery{Search: "heart", Limit: 5, Named: true})
	if !strings.Contains(sql, "coalesce(name, '') FROM") || !strings.Contains(sql, "lower(coalesce(name, '')) LIKE ?") || len(params) != 3 {
		t.Fatalf("sql %s params %v", sql, params)
	}
	plain, _ := ProductsSQL("rollup_x_product", "", ProductQuery{Limit: 5})
	if strings.Contains(plain, "name") {
		t.Fatalf("an unnamed rollup reads no name column: %s", plain)
	}
	rows := [][]string{{"85123A", "", "96066", "5507", "1494", "253720.02", "0", "", "1494", "", "1", "", "5304", "", "WHITE HANGING HEART T-LIGHT HOLDER"}}
	got, _, err := ReadProducts(rows)
	if err != nil || got[0].Name != "WHITE HANGING HEART T-LIGHT HOLDER" {
		t.Fatalf("%+v %v", got, err)
	}
}
