package askceap

import (
	"errors"
	"math/rand/v2"
	"regexp"
	"strings"
	"testing"
)

type refusalCase struct {
	name string
	plan Plan
	want string
}

func TestTheSQLCheckRefusesUnsafePlans(t *testing.T) {
	for _, c := range refusalCases() {
		t.Run(c.name, func(t *testing.T) {
			_, err := Check(taxiScope(), c.plan)
			var r *Refusal
			if !errors.As(err, &r) || !strings.Contains(r.Reason, c.want) {
				t.Fatalf("want a refusal with %q, got %v", c.want, err)
			}
		})
	}
}

func refusalCases() []refusalCase {
	cube := func(edit func(*Plan)) Plan { p := boroughPlan(); edit(&p); return p }
	base := func(edit func(*Plan)) Plan {
		p := Plan{Table: "ds_nyc_yellow", Measures: []Measure{{Name: "rides", Measure: "count"}}, Limit: 10}
		edit(&p)
		return p
	}
	return []refusalCase{
		{"unknown table", cube(func(p *Plan) { p.Table = "ds_other" }), "may not read"},
		{"no grain", cube(func(p *Plan) { p.Grain = "" }), "must name its grain"},
		{"unknown grain", cube(func(p *Plan) { p.Grain = "week" }), "no grain"},
		{"no limit", cube(func(p *Plan) { p.Limit = 0 }), "limit"},
		{"limit over 100", cube(func(p *Plan) { p.Limit = 500 }), "limit"},
		{"base measure on the cube", cube(func(p *Plan) { p.Measures[0].Measure = "max" }), "not a cube measure"},
		{"group on a key no grain keeps", cube(func(p *Plan) { p.Groups = []string{"band"}; p.Order = nil }), "keeps no"},
		{"join on a source not loaded", cube(func(p *Plan) { p.Join = "weather" }), "has not loaded"},
		{"quantile off a digest grain", cube(func(p *Plan) { p.Join = ""; p.Filters = nil; p.Measures[0].Measure = "quantile:fare_amount:0.5" }), "no spread"},
		{"by_value with no kind", cube(func(p *Plan) { p.Grain = "by_value"; p.Join = ""; p.Filters = nil }), "kind"},
		{"hidden column", base(func(p *Plan) { p.Groups = []string{"rider_email"} }), "hidden"},
		{"hash column", base(func(p *Plan) { p.Measures[0].Column = "medallion__h" }), "hidden"},
		{"missing column", base(func(p *Plan) { p.Groups = []string{"tip"} }), "holds no column"},
		{"fine group", base(func(p *Plan) { p.Groups = []string{"fare_amount"} }), "at most 1000"},
		{"uncut time group", base(func(p *Plan) { p.Groups = []string{"pickup_datetime"} }), "by hour, day"},
		{"equality on a fine number", base(func(p *Plan) { p.Filters = []Filter{{Column: "fare_amount", Op: "=", Value: 12.5}} }), "by a range"},
		{"grain on a base table", base(func(p *Plan) { p.Grain = "day" }), "no grain"},
		{"cube aggregate on base", base(func(p *Plan) { p.Measures[0].Measure = "rows" }), "not one of"},
		{"bad op", base(func(p *Plan) { p.Filters = []Filter{{Column: "vendor_id", Op: "like", Value: "C%"}} }), "op"},
		{"bad name", base(func(p *Plan) { p.Measures[0].Name = "x; drop" }), "plain name"},
	}
}

func TestAGrainThatLacksAKeyMovesToTheSmallestGrainThatHoldsIt(t *testing.T) {
	p := boroughPlan()
	p.Grain = "month"
	p.Groups = []string{"year", "borough"}
	c, err := Check(taxiScope(), p)
	if err != nil || c.Plan.Grain != "place_day" || c.Plan.Groups[1] != "zones.borough" {
		t.Fatalf("%v %+v", err, c.Plan)
	}
}

func TestATextValueMatchesWithCaseFoldedOrAsksToClarify(t *testing.T) {
	c, err := Check(taxiScope(), boroughPlan())
	if err != nil || c.Plan.Filters[0].Column != "year" || c.Plan.Filters[0].Value.([]any)[0] != "2015" || c.Plan.Filters[1].Value != "Manhattan" {
		t.Fatalf("filters not canonical: %+v", c.Plan.Filters)
	}
	p := boroughPlan()
	p.Filters[0].Value = "Manhatan"
	if c, err = Check(taxiScope(), p); err != nil || c.Plan.Filters[1].Value != "Manhattan" {
		t.Fatalf("a spelling variant did not match its value: %v", err)
	}
	p.Filters[0].Value = "Manhatn"
	_, err = Check(taxiScope(), p)
	var cl *Clarify
	if !errors.As(err, &cl) || cl.Nearest[0] != "Manhattan" || len(cl.Nearest) != 3 {
		t.Fatalf("clarify %v", err)
	}
}

var (
	versionRule = regexp.MustCompile(`_dataset_version = \d+`)
	grainRule   = regexp.MustCompile(`c\.grain = '[a-z_]+'`)
	smallRule   = regexp.MustCompile(`HAVING (sum\(c\."rows"\)|COUNT\(\*\)) >= 20`)
)

func TestEveryRenderedSQLKeepsTheVersionGrainSmallGroupAndLimitRules(t *testing.T) {
	rng := rand.New(rand.NewPCG(1, 2))
	passed := 0
	for range 3000 {
		p := randomPlan(rng)
		c, err := Check(taxiScope(), p)
		if err != nil {
			continue
		}
		passed++
		q := Render(&c)
		for _, sql := range []string{q.SQL, q.Total} {
			checkRendered(t, &c, sql)
		}
	}
	if passed < 200 {
		t.Fatalf("only %d random plans passed the check", passed)
	}
}

func checkRendered(t *testing.T, c *Checked, sql string) {
	t.Helper()
	if sql == "" {
		return
	}
	if !versionRule.MatchString(sql) || !smallRule.MatchString(sql) || c.Table.Cube && !grainRule.MatchString(sql) {
		t.Fatalf("rules missing in %s", sql)
	}
	if !regexp.MustCompile(`LIMIT (\d|[1-9]\d|100)$`).MatchString(sql) {
		t.Fatalf("no limit of at most 100: %s", sql)
	}
	if strings.Contains(sql, "rider_email") || strings.Contains(sql, "__h") || strings.Contains(sql, "_part") {
		t.Fatalf("a hidden column reached the SQL: %s", sql)
	}
	if !c.Table.Cube && !strings.Contains(sql, `c."fare_amount" >= 0`) {
		t.Fatalf("the clean rule is missing on a base table: %s", sql)
	}
}

func randomPlan(rng *rand.Rand) Plan {
	pick := func(xs ...string) string { return xs[rng.IntN(len(xs))] }
	tables := []string{"ds_nyc_yellow__cube", "ds_nyc_yellow"}
	p := Plan{Table: pick(tables...), Limit: rng.IntN(120)}
	if p.Table == tables[0] {
		p.Grain = pick("", "base", "month", "hour_day", "place_band", "day", "place_day", "by_value")
		p.Measures = []Measure{{Name: "m", Measure: pick("rows", "clean_rows", "sum:fare_amount", "mean:tip_amount", "share:clean_rows/rows", "quantile:fare_amount:0.5", "max")}}
		p.Groups = []string{pick("year", "place", "hour", "day_type", "zones.borough", "month")}[:rng.IntN(2)]
		p.Join = pick("", "zones")
		if rng.IntN(2) == 0 {
			p.Filters = []Filter{{Column: pick("kind", "day_type", "year"), Op: "=", Value: pick("payment_type", "weekday", "2015")}}
		}
		return p
	}
	p.Measures = []Measure{{Name: "m", Measure: pick("count", "sum", "avg", "max", "approx_percentile:0.9"), Column: pick("", "fare_amount", "rider_email", "vendor_id")}}
	p.Groups = []string{pick("vendor_id", "payment_type", "day:pickup_datetime", "rider_email", "medallion__h")}[:rng.IntN(2)]
	return p
}
