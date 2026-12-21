package modelrecipe

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"
	"github.com/google/go-cmp/cmp/cmpopts"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/models/brain"
)

func readFiles(t *testing.T, glob string) map[string][]byte {
	t.Helper()
	paths, err := filepath.Glob(filepath.Join("testdata", glob))
	if err != nil || len(paths) == 0 {
		t.Fatalf("no testdata for %s: %v", glob, err)
	}
	out := map[string][]byte{}
	for _, p := range paths {
		raw, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		out[filepath.Base(p)] = raw
	}
	return out
}

func throughJSON(t *testing.T, r Recipe) Recipe {
	t.Helper()
	raw, err := r.Encode()
	if err != nil {
		t.Fatal(err)
	}
	back, err := Parse(raw)
	if err != nil {
		t.Fatalf("parse %s: %v", raw, err)
	}
	return back
}

func testPrograms(t *testing.T) map[string]program.Spec {
	t.Helper()
	out := map[string]program.Spec{}
	for name, raw := range readFiles(t, "programs/*.yaml") {
		b, problems := program.ParseBundle(raw, []byte("SELECT 1"))
		if len(problems) > 0 {
			t.Fatalf("%s: %v", name, problems)
		}
		out[name] = b.Spec
	}
	peak, err := program.PeakPushBundle(program.PeakPushPlan{Dataset: "nyc_yellow", Place: "pulocationid", PlanID: "pp-nyc-1",
		Slots: []program.PushSlot{{Zone: "161", Held: "237", At: "2016-06-03T18:00", SendAt: "2016-06-03T17:15", Text: "Busy near you soon"}}})
	if err != nil {
		t.Fatal(err)
	}
	out["peak-push"] = peak.Spec
	rank := out["fixtures-olist.yaml"]
	rank.Program, rank.Schedule = "olist-ranked", "cron(0 2 * * ? *)"
	rank.Rank = &program.Rank{Model: "olist-reach", Label: "answered", Features: "SELECT 1", MinGainAtBudget: 0.03, BudgetPerDay: 200, Serving: program.ServingOnline}
	out["ranked"] = rank
	return out
}

func TestCompileRoundTripsEveryProgram(t *testing.T) {
	for name, spec := range testPrograms(t) {
		r := throughJSON(t, FromProgram(spec))
		got := CompileProgram(r)
		if d := cmp.Diff(spec, got, cmpopts.EquateEmpty()); d != "" {
			t.Errorf("%s: compile does not give back the program (-want +got):\n%s", name, d)
		}
		if _, err := Compile(r); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestCompileRoundTripsEveryBrainSpec(t *testing.T) {
	for name, raw := range readFiles(t, "specs/*.json") {
		var spec brain.Spec
		if err := json.Unmarshal(raw, &spec); err != nil {
			t.Fatal(err)
		}
		r := throughJSON(t, FromBrainSpec(spec))
		c, err := Compile(r)
		if err != nil || c.Brain == nil {
			t.Fatalf("%s: compile = %+v, %v", name, c, err)
		}
		if d := cmp.Diff(spec, *c.Brain, cmpopts.EquateEmpty()); d != "" {
			t.Errorf("%s (-want +got):\n%s", name, d)
		}
	}
}

func TestCompileRoundTripsEveryPlanOutcome(t *testing.T) {
	for name, raw := range readFiles(t, "plans/*.json") {
		var plan brain.Plan
		if err := json.Unmarshal(raw, &plan); err != nil {
			t.Fatal(err)
		}
		for _, o := range plan.Outcomes {
			r := throughJSON(t, FromPlanOutcome(plan, o))
			c, err := Compile(r)
			if err != nil || c.Plan == nil {
				t.Fatalf("%s %s: %+v %v", name, o.Name, c, err)
			}
			want := plan
			want.Outcomes = []brain.Outcome{o}
			if d := cmp.Diff(want, *c.Plan, cmpopts.EquateEmpty(), cmpopts.IgnoreFields(brain.Table{}, "SpanDays")); d != "" {
				t.Errorf("%s %s (-want +got):\n%s", name, o.Name, d)
			}
		}
	}
}

func loadRecipe(t *testing.T, name string) Recipe {
	t.Helper()
	raw := readFiles(t, "recipes/"+name+".json")[name+".json"]
	r, err := Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func TestForecastAndSegmentCompile(t *testing.T) {
	c, err := Compile(loadRecipe(t, "nyc-yellow-busy-zone-hours"))
	if err != nil || c.Forecast == nil {
		t.Fatalf("%+v %v", c, err)
	}
	if c.Forecast.ZoneShare != 0.95 || c.Forecast.HorizonDays != 14 || len(c.Forecast.Measures) != 2 || c.Forecast.Lags["8-14"][0] != 14 {
		t.Fatalf("forecast = %+v", c.Forecast)
	}
	if c.Program.Approve != "every_run" || c.Program.Holdout != 0.5 {
		t.Fatalf("program = %+v", c.Program)
	}
	seg := Recipe{Schema: 1, RecipeID: "seg-test", Family: "f", Table: "t", Purpose: PurposeSegment, Unit: Unit{Kind: UnitCustomer, Key: []string{"c"}},
		Blocks: map[string]Block{BlockTarget: defaultBlock(TargetSettings{Segments: 5})}}
	sc, err := Compile(seg)
	if err != nil || sc.Segment.Segments != 5 || sc.Segment.Key[0] != "c" {
		t.Fatalf("%+v %v", sc, err)
	}
	empty, err := CompileForecast(Recipe{RecipeID: "x"})
	if err != nil || empty.ZoneShare != 0.95 || empty.Measures[0] != "rides" || !empty.Calendar {
		t.Fatalf("%+v %v", empty, err)
	}
}

func TestCompileRefusesAClassifyRecipeWithNoLabel(t *testing.T) {
	r := Recipe{RecipeID: "no-label", Purpose: PurposeClassify, Blocks: map[string]Block{}}
	if _, err := Compile(r); err == nil {
		t.Fatal("want an error")
	}
	if _, err := CompileBrainSpec(r); err == nil {
		t.Fatal("want an error")
	}
	if _, err := CompilePlan(r, nil); err == nil {
		t.Fatal("want an error")
	}
	if _, err := Compile(r); !errors.Is(err, ErrLabelShape) {
		t.Fatalf("a label of neither shape: %v", err)
	}
	bad := Recipe{RecipeID: "bad", Purpose: PurposeClassify, Blocks: map[string]Block{BlockTarget: {Settings: json.RawMessage(`{"nope":1}`)}}}
	if _, err := Compile(bad); err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v", err)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{"label-olist_orders-late": "label-olist-orders-late", "9x": "m-9x", "Repurchase": "repurchase"} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
	}
	if len(Slug(strings.Repeat("a", 100))) != 80 {
		t.Fatal("slug is not cut at 80")
	}
}

func TestProofThreeCompilesToRepurchaseWithItsHorizon(t *testing.T) {
	r := loadRecipe(t, "retail-repeat-buyers")
	c, err := Compile(r)
	if err != nil || c.Plan == nil {
		t.Fatalf("%+v %v", c, err)
	}
	o := c.Plan.Outcomes[0]
	if o.Name != brain.Repurchase || o.HorizonDays != 90 || o.Horizon() != 90 || c.Plan.Orders.Person != "customerid" || o.Label != "The buyer orders again within 90 days" {
		t.Fatalf("outcome %+v orders %+v", o, c.Plan.Orders)
	}
	short := brain.Plan{Dataset: "online_retail_full", Orders: &brain.Table{Dataset: "online_retail_full", Key: "invoiceno", Person: "customerid", SpanDays: 60}}
	if _, err := CompilePlan(r, &short); err == nil || !strings.Contains(err.Error(), "90 days of data; the data covers 60 days") {
		t.Fatalf("short data: %v", err)
	}
	noBuyer := brain.Plan{Dataset: "online_retail_full", Orders: &brain.Table{Dataset: "online_retail_full", Key: "invoiceno"}}
	if _, err := CompilePlan(r, &noBuyer); err == nil || !strings.Contains(err.Error(), "a buyer on each order") {
		t.Fatalf("no buyer: %v", err)
	}
	if _, err := CompilePlan(r, &brain.Plan{Dataset: "x"}); err == nil || !strings.Contains(err.Error(), "orders table") {
		t.Fatalf("no orders: %v", err)
	}
	if (brain.Outcome{}).Horizon() != brain.RepeatDays {
		t.Fatal("default horizon")
	}
	custom := setBlock(r, BlockTarget, `{"label":"custom","table":"online_retail_full","key":"customerid","time":"invoicedate","condition":"\"quantity\" > 10","horizonDays":30}`)
	cc, err := CompilePlan(custom, &short)
	if err != nil || cc.Outcomes[0].Custom.HorizonDays != 30 || cc.Outcomes[0].Name != "retail-repeat-buyers" {
		t.Fatalf("custom %+v %v", cc, err)
	}
	if _, err := CompilePlan(setBlock(r, BlockTarget, `{"label":"custom"}`), &short); err == nil {
		t.Fatal("an empty custom label compiled")
	}
}
