package analyst

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/understand/askceap"
)

const (
	sonnet = "us.anthropic.claude-sonnet-4-6"
	haiku  = "us.anthropic.claude-haiku-4-5-20251001-v1:0"
)

func analyst(main, repair *fakeModel, b *fakeBudget) *Analyst {
	return &Analyst{Main: main, Repair: repair, MainID: sonnet, RepairID: haiku, Budget: b}
}

func TestProposeRepairsUpToTwice(t *testing.T) {
	b := &fakeBudget{}
	main, repair := &fakeModel{replies: []string{"not json"}}, &fakeModel{replies: []string{`{"hypotheses": []}`, goodReply}}
	p, err := analyst(main, repair, b).Propose(context.Background(), "ops", &Brief{Dataset: "nyc_yellow", Tables: briefTables(taxiScope())})
	if err != nil || len(p.Ideas) != 3 || p.Calls != 3 || p.ModelID != haiku || b.spent < 0.059 {
		t.Fatalf("want 3 ideas after 2 repairs, got %+v, %v", p, err)
	}
	if !strings.Contains(repair.users[0], "It broke the schema") || !strings.Contains(main.users[0], `"dataset":"nyc_yellow"`) {
		t.Fatal("the repair call carries the error and the main call the brief")
	}
	main, repair = &fakeModel{replies: []string{goodReply}}, &fakeModel{}
	if p, err := analyst(main, repair, b).Propose(context.Background(), "ops", &Brief{Tables: briefTables(taxiScope())}); err != nil || p.ModelID != sonnet || p.Calls != 1 {
		t.Fatalf("a good first reply needs no repair, got %+v, %v", p, err)
	}
}

func TestProposeFailures(t *testing.T) {
	bad := &fakeModel{replies: []string{"x", "y", "z"}}
	if _, err := analyst(&fakeModel{replies: []string{"w"}}, bad, &fakeBudget{}).Propose(context.Background(), "ops", &Brief{}); err == nil || len(bad.users) != MaxRepairs {
		t.Fatalf("want an error after %d repairs, got %v with %d repairs", MaxRepairs, err, len(bad.users))
	}
	if _, err := analyst(&fakeModel{}, &fakeModel{}, &fakeBudget{aiRefuse: errors.New("cap")}).Propose(context.Background(), "ops", &Brief{}); err == nil {
		t.Fatal("a refused AI cost check stops the call")
	}
	if _, err := analyst(&fakeModel{}, &fakeModel{}, &fakeBudget{}).Propose(context.Background(), "ops", &Brief{}); err == nil {
		t.Fatal("a failed model call is an error")
	}
}

func TestRunStoresEveryIdeaInTheLoaderShape(t *testing.T) {
	r := newRunner()
	k := checker(taxiScope(), r)
	k.Curated = fakeCurated{"yellow_vs_fhv": {Measure: "fhv", Grain: "year", Words: "for-hire pickups", FirstAt: "2015", LastAt: "2016", First: 100, Last: 200, FirstRows: 100, LastRows: 200}}
	r.series(t, k.Scope, zonePlan(), []string{"2015", "1000", "1000"}, []string{"2016", "800", "800"})
	reply := `{"hypotheses": [` + ideaJSON(zonePlanJSON, "down") + `,` + ideaJSON(zonePlanJSON, "up") +
		`, {"claim": "For-hire pickups rose.", "kind": "curated", "checks": [{"curated": "yellow_vs_fhv", "expect": "up"}]}]}`
	store := &fakeStore{}
	run := &Run{Analyst: analyst(&fakeModel{replies: []string{reply}}, &fakeModel{}, &fakeBudget{}), Checker: k, Store: store, RunID: "jr_1"}
	rec, err := run.Do(context.Background(), &Inputs{Dataset: "nyc_yellow", Version: 2, Scope: k.Scope, Cells: months(2013, 48, 1000)})
	if err != nil {
		t.Fatalf("Do: %v", err)
	}
	if rec.Line != "CEAP tested 3 ideas: 2 held, 0 did not, 1 repeated a number already shown." || rec.Judge.Passed || rec.Judge.Value != 2 || rec.Judge.Name != JudgeName {
		t.Fatalf("unexpected record: %+v", rec)
	}
	body := store.objects["hypotheses/nyc_yellow/000002/jr_1.json"]
	var doc map[string]any
	if err := json.Unmarshal(body, &doc); err != nil {
		t.Fatalf("the record is not JSON: %v", err)
	}
	item := doc["items"].([]any)[0].(map[string]any)
	for _, col := range []string{"hypothesis_id", "claim", "kind", "checks", "verdict", "effect", "min_effect", "text", "reason", "novel", "model_id"} {
		if _, ok := item[col]; !ok {
			t.Fatalf("an item misses the loader column %s: %v", col, item)
		}
	}
	if item["model_id"] != sonnet || doc["judge"].(map[string]any)["bar"] != float64(JudgeBar) {
		t.Fatalf("unexpected item: %v", doc)
	}
}

func TestRunStopsOnAFailedProposal(t *testing.T) {
	run := &Run{Analyst: analyst(&fakeModel{}, &fakeModel{}, &fakeBudget{}), Checker: checker(taxiScope(), newRunner()), Store: &fakeStore{}}
	if _, err := run.Do(context.Background(), &Inputs{Dataset: "nyc_yellow"}); err == nil {
		t.Fatal("want the proposal error")
	}
}

func TestCountLine(t *testing.T) {
	c := Count([]Result{{Verdict: VerdictHeld, Novel: true}, {Verdict: VerdictRepeat}, {Verdict: VerdictCannotCheck}})
	if got := c.Line(); got != "CEAP tested 2 ideas: 1 held, 0 did not, 1 repeated a number already shown. 1 more could not be checked, so it is not counted." {
		t.Fatalf("got %q", got)
	}
	if got := Count([]Result{{Verdict: VerdictDidNotHold}}).Line(); got != "CEAP tested 1 idea: 0 held, 1 did not." {
		t.Fatalf("got %q", got)
	}
}

const zonePlanJSON = `{"table": "ds_nyc_yellow__cube", "grain": "place_day", "measures": [{"name": "rides", "measure": "rows"}], "groups": ["year"],
 "filters": [{"column": "place", "op": "=", "value": "237"}, {"column": "day_type", "op": "=", "value": "weekday"}, {"column": "day", "op": ">=", "value": "2015-07-01"}], "limit": 10}`

func ideaJSON(plan, expect string) string {
	return `{"claim": "Weekday rides in zone 237 moved.", "kind": "trend", "checks": [{"plan": ` + plan + `, "expect": "` + expect + `"}]}`
}

func TestAnIdeaOverAMeasureTheBriefDoesNotOfferIsSentBackThenRefusedUncounted(t *testing.T) {
	bad := `{"hypotheses": [{"claim": "Night rides rose.", "kind": "trend", "checks": [{"plan": {"table": "ds_nyc_yellow__cube", "grain": "place_day",
 "measures": [{"name": "night rides share", "measure": "share:night/rows"}], "groups": ["day"], "limit": 10}, "expect": "up"}]}]}`
	repair := &fakeModel{replies: []string{bad, bad}}
	p, err := analyst(&fakeModel{replies: []string{bad}}, repair, &fakeBudget{}).Propose(context.Background(), "ops", &Brief{Tables: briefTables(taxiScope())})
	if err != nil || len(p.Ideas) != 0 || len(p.Refused) != 1 || !strings.Contains(p.Refused[0].Reason, `"share:night/rows" is not in`) {
		t.Fatalf("%+v %v", p, err)
	}
	if len(repair.users) != MaxRepairs || !strings.Contains(repair.users[0], "copy every table, grain and measure") {
		t.Fatalf("the misfit goes back to the model with why: %d %q", len(repair.users), repair.users)
	}
	ideas := []Idea{{Claim: "x", Kind: "trend", Checks: []Check{{Plan: &askceap.Plan{Measures: []askceap.Measure{{Name: "CASH_OUT rows", Measure: "rows"}, {Name: "rides", Measure: "rows"}}}}}}}
	nameLabels(ideas)
	if got := ideas[0].Checks[0].Plan.Measures; got[0].Name != "m1" || got[1].Name != "rides" {
		t.Fatalf("%+v", got)
	}
	b := &Brief{Tables: briefTables(taxiScope())}
	odd := Idea{Claim: "y", Kind: "trend", Checks: []Check{{Plan: &askceap.Plan{Table: "ds_nyc_yellow__cube", Grain: "place_day",
		Measures: []askceap.Measure{{Name: "m1", Measure: "rows"}}, Filters: []askceap.Filter{{Column: "weekday_name", Op: "=", Value: "Mon"}}}}}}
	if why := b.misfit(odd); !strings.Contains(why, `"weekday_name" is not a key`) {
		t.Fatalf("%q", why)
	}
	if got := listValue("between", "0,3"); len(got.([]any)) != 2 || listValue("=", "10,000 to 100,000") != "10,000 to 100,000" {
		t.Fatalf("%v", got)
	}
}
