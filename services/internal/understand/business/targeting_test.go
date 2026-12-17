package business

import (
	"context"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

func reviewGroup() Group {
	g := shopGroup()
	g.Tables[0].Columns[4].TopValues = []dataset.TopValue{{Value: "shipped", Count: 10}, {Value: "delivered", Count: 900}}
	g.Tables[0].Columns = append([]dataset.ColumnProfile{timeCol("estimated_delivery"), timeCol("delivered_carrier_at")}, g.Tables[0].Columns...)
	lines := Table{Dataset: "lines", Version: 4, Key: []string{"order_id", "order_item_id"}, Columns: []dataset.ColumnProfile{
		col("order_id", "string", 1000, 1200), col("order_item_id", "bigint", 3, 1200), col("product_id", "string", 300, 1200),
	}}
	g.Tables = append(g.Tables, lines)
	return g
}

func TestFindReviewRolesReadsRolesFromProfiles(t *testing.T) {
	r, ok := FindReviewRoles(reviewGroup())
	if !ok {
		t.Fatal("no roles found")
	}
	got := []string{r.Orders.Dataset, r.Reviews.Dataset, r.Lines.Dataset, r.Item, r.Status, r.Done, r.At, r.Owner}
	want := []string{"orders", "reviews", "lines", "product_id", "status", "delivered", "delivered_at", `u."person_id"`}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("roles = %v, want %v", got, want)
		}
	}
}

func TestFindReviewRolesNeedsItemsAndReviews(t *testing.T) {
	cases := map[string]func(g *Group){
		"no lines":   func(g *Group) { g.Tables = g.Tables[:3] },
		"no reviews": func(g *Group) { g.Tables = append(g.Tables[:1], g.Tables[2:]...) },
		"no status":  func(g *Group) { g.Tables[0].Columns[6].Name = "region" },
	}
	for name, change := range cases {
		g := reviewGroup()
		change(&g)
		if _, ok := FindReviewRoles(g); ok {
			t.Errorf("%s: roles found", name)
		}
	}
}

func TestTargetSQLPinsEveryTableAndRanks(t *testing.T) {
	r, _ := FindReviewRoles(reviewGroup())
	sql := TargetSQL(r)
	for _, pin := range []string{`"ds_orders" WHERE _dataset_version = 1)`, `"ds_lines" WHERE _dataset_version = 4)`, `"ds_reviews" WHERE _dataset_version = 3)`, `"ds_people" WHERE _dataset_version = 2)`} {
		if !strings.Contains(sql, pin) {
			t.Fatalf("missing pin %s in %s", pin, sql)
		}
	}
	if !strings.Contains(sql, "ORDER BY s.n DESC, own.delivered DESC, coalesce(p.reviews, 0) DESC") {
		t.Fatalf("ranking missing: %s", sql)
	}
}

func TestTargetFactsCountsOwnersAndPastReviewers(t *testing.T) {
	r, _ := FindReviewRoles(reviewGroup())
	rows := [][]string{{"p1", "u1", "7", "2018-08-01", "1", "162", "135", "141", "9"}, {"p2", "u2", "3", "2018-07-01", "0", "162", "135", "141", "9"}}
	f := targetFacts(r, "SQL", rows)
	if len(f) != 1 || f[0].Kind != "target" || f[0].Support != 135 || len(f[0].Chart) != 2 {
		t.Fatalf("facts = %+v", f)
	}
	for _, s := range []string{"162 product id values", "135 people own 141", "9 of these people"} {
		if !strings.Contains(f[0].Question+f[0].Finding, s) {
			t.Fatalf("%q missing in %s %s", s, f[0].Question, f[0].Finding)
		}
	}
	if targetFacts(r, "SQL", nil) != nil || targetFacts(r, "SQL", [][]string{{"p", "u", "1", "d", "0", "0", "0", "0", "0"}}) != nil {
		t.Fatal("empty result must give no fact")
	}
}

func TestTargetNextIsAValidProgram(t *testing.T) {
	r, _ := FindReviewRoles(reviewGroup())
	b, problems := program.ParseBundle([]byte(TargetSpec(r)), []byte(TargetGaps(r)))
	if len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	if rules, _ := program.ValidateRules(b); len(rules) > 0 {
		t.Fatalf("rules = %v", rules)
	}
	f := targetFacts(r, "SQL", [][]string{{"p1", "u1", "7", "2018-08-01", "1", "5", "4", "3", "1"}})
	if PlanNext(&f[0], true).Spec == "" || !strings.Contains(f[0].Next.Gaps, "{{dataset:lines}}") {
		t.Fatalf("next = %+v", f[0].Next)
	}
}

func TestPatternFloorOnlyWhenMiningFindsTooLittle(t *testing.T) {
	g := Group{Tables: []Table{{Dataset: "sales", Version: 1, Key: []string{"id"}, Columns: []dataset.ColumnProfile{
		{Name: "id", TopValues: []dataset.TopValue{{Value: "1", Count: 1}, {Value: "2", Count: 1}}},
		{Name: "product_code", RowCount: 50, TopValues: []dataset.TopValue{{Value: "A", Count: 9}, {Value: "B", Count: 3}}},
		{Name: "region", TopValues: []dataset.TopValue{{Value: "x", Count: 9}, {Value: "y", Count: 3}}},
	}}}}
	f := PatternFacts(g)
	if len(f) != 1 || f[0].Kind != "pattern" || !strings.Contains(f[0].Finding, `"A" is the most frequent product code, in 9 of 50 rows`) {
		t.Fatalf("facts = %+v", f)
	}
	res, err := Mine(t.Context(), emptyRunner{}, g)
	if err != nil || len(res.Questions) != 1 {
		t.Fatalf("mine = %+v %v", res, err)
	}
}

type emptyRunner struct{}

func (emptyRunner) RunQuery(context.Context, string, []string) ([]readout.Row, error) {
	return nil, nil
}

func TestTargetRanksByModelScoreWhenAChampionExists(t *testing.T) {
	g := reviewGroup()
	g.Model = &Model{Name: "response-propensity", Version: 7, Program: "review-request"}
	r, _ := FindReviewRoles(g)
	sql := TargetSQL(r)
	for _, s := range []string{`"scores_review_request" WHERE model_version = 7`, "ORDER BY s.n DESC, own.score DESC NULLS LAST, own.delivered DESC"} {
		if !strings.Contains(sql, s) {
			t.Fatalf("%q missing in %s", s, sql)
		}
	}
	f := targetFacts(r, sql, [][]string{{"p1", "u1", "7", "2018-08-01", "1", "5", "4", "3", "1", "2"}})
	if !strings.Contains(f[0].Finding, "response-propensity v7 score (2 of these people are scored)") {
		t.Fatalf("finding = %s", f[0].Finding)
	}
	if none := targetFacts(r, sql, [][]string{{"p1", "u1", "7", "2018-08-01", "1", "5", "4", "3", "1", "0"}}); !strings.Contains(none[0].Finding, "scored none of these people yet") {
		t.Fatalf("finding = %s", none[0].Finding)
	}
	b, problems := program.ParseBundle([]byte(f[0].Next.Spec), []byte(f[0].Next.Gaps))
	if len(problems) > 0 || b.Spec.Rank == nil || b.Spec.Rank.Model != "response-propensity" {
		t.Fatalf("spec = %s problems = %v", f[0].Next.Spec, problems)
	}
}

func TestTargetSaysRuleOrderWithoutAChampion(t *testing.T) {
	r, _ := FindReviewRoles(reviewGroup())
	f := targetFacts(r, "SQL", [][]string{{"p1", "u1", "7", "2018-08-01", "1", "5", "4", "3", "1"}})
	if !strings.Contains(f[0].Finding, "no trained response model yet") || strings.Contains(f[0].Next.Spec, "rank:") {
		t.Fatalf("fact = %+v", f[0])
	}
}

type fakeChampions map[string]registry.Version

func (f fakeChampions) GetChampion(_ context.Context, name string) (registry.Version, bool, error) {
	v, ok := f[name]
	return v, ok, nil
}

func TestFindModelPicksTheChampionOfAnAnsweredProgram(t *testing.T) {
	progs := []program.Version{
		{ID: "catalog", SpecYAML: "program: catalog\n"},
		{ID: "fraud", SpecYAML: "program: fraud\nsuccess: loss_vs_holdout\nrank:\n  model: fraud-risk\n"},
		{ID: "review-request", SpecYAML: "program: review-request\nsuccess: answered\nrank:\n  model: response-propensity\n"},
	}
	champs := fakeChampions{"response-propensity": {Version: 7, Program: "review-request"}, "fraud-risk": {Version: 2, Program: "fraud"}}
	m, err := FindModel(t.Context(), champs, progs)
	if err != nil || m == nil || m.Version != 7 || m.Name != "response-propensity" {
		t.Fatalf("model = %+v %v", m, err)
	}
	if m, _ := FindModel(t.Context(), fakeChampions{}, progs); m != nil {
		t.Fatalf("model without champion = %+v", m)
	}
	if m, _ := FindModel(t.Context(), nil, progs); m != nil {
		t.Fatal("nil champions must give no model")
	}
}
