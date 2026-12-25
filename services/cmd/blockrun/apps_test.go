package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

var appSHA = strings.Repeat("ab", 32)

func TestSwapRefusesTrainJudgeAcceptAndTheArmStepByName(t *testing.T) {
	for _, b := range []string{mr.BlockTrain, mr.BlockJudge, mr.BlockAccept, mr.BlockArm} {
		in := &runner.BlockInput{Block: b, Version: mr.Block{Source: mr.SourceCode, App: &mr.AppRef{App: "evil", SHA256: appSHA}}}
		if _, ok, err := swapBlock(context.Background(), in); ok || err == nil || !strings.Contains(err.Error(), "CEAP's own code only") {
			t.Errorf("%s: ok %v err %v", b, ok, err)
		}
	}
}

func TestTheSelectContractCheck(t *testing.T) {
	known := map[string]string{"h1": "c1", "h2": "c2", "h3": "c3"}
	picked, dropped, err := CheckSelectRows([]map[string]any{{"unitKey": "h2", "rank": 2.0, "why": "x"}, {"unitKey": "h1", "rank": 1.0, "reason": "best"}}, known)
	if err != nil || !slices.Equal(picked, []string{"c1", "c2"}) || dropped != 1 {
		t.Fatalf("%v %d %v", picked, dropped, err)
	}
	for name, rows := range map[string][]map[string]any{
		"no arm column":    {{"unitKey": "h1", "arm": "treated"}},
		"no holdout":       {{"unitKey": "h1", "holdout": true}},
		"not in the input": {{"unitKey": "raw-customer-id"}},
		"twice":            {{"unitKey": "h1"}, {"unitKey": "h1"}},
		"whole number":     {{"unitKey": "h1", "rank": "first"}},
		"no unitKey":       {{"key": "h1"}},
		"no list":          nil,
	} {
		if _, _, err := CheckSelectRows(rows, known); err == nil {
			t.Errorf("%s: passed the contract check", name)
		}
	}
}

func TestTheSendContractCheck(t *testing.T) {
	known := map[string]string{"h1": "161#2016-06-02#8"}
	if m, _, err := CheckSendRows([]map[string]any{{"unitKey": "h1", "message": "Busy hour ahead"}}, known); err != nil || m["161#2016-06-02#8"] != "Busy hour ahead" {
		t.Fatalf("%v %v", m, err)
	}
	if _, _, err := CheckSendRows([]map[string]any{{"unitKey": "h2", "message": "held twin"}}, known); err == nil {
		t.Fatal("a message to a unit outside the treated list passed")
	}
	if _, _, err := CheckSendRows([]map[string]any{{"unitKey": "h1", "message": strings.Repeat("x", 301)}}, known); err == nil {
		t.Fatal("a long message passed")
	}
}

// appRig is a block rig whose runner swaps code blocks, with the app's bundle record uploaded to the recipe's family.
type appRig struct {
	*rig
	s3 *recipetest.S3
}

func newAppRig(t *testing.T, family string, blocks ...string) *appRig {
	t.Helper()
	g := newRig(t)
	g.r = runner.New(runner.Deps{Store: g.store, Objects: g.lake.s3, Bucket: "artifacts", Metrics: &recipetest.Metrics{}, Stage: "dev",
		Handlers: Handlers(), Swap: swapBlock, Now: func() time.Time { return testNow }})
	old := apps
	apps = &appState{store: g.store}
	t.Cleanup(func() { apps = old })
	var bas []app.BlockApp
	for _, b := range blocks {
		bas = append(bas, app.BlockApp{Block: b, Purposes: []string{mr.PurposeClassify, mr.PurposeForecast}, Runtime: "glue", Entry: b + "/job.py",
			Cost: app.StageCost{RowsPerWorkerSecond: 1000}})
	}
	if g.lake.s3.Objects == nil {
		g.lake.s3.Objects = map[string]string{}
	}
	body, _ := json.Marshal(app.BlockBundle{App: "top-select", Version: "1.0.0", SHA256: appSHA, Family: family, Blocks: bas})
	g.lake.s3.Objects[app.BundleRecordKey("top-select", appSHA)] = string(body)
	return &appRig{rig: g, s3: g.lake.s3}
}

func codeVersion(rec mr.Recipe, block string) mr.Recipe {
	rec.Blocks = maps.Clone(rec.Blocks)
	b := rec.Blocks[block]
	b.Source, b.Version, b.App = mr.SourceCode, b.Version+1, &mr.AppRef{App: "top-select", SHA256: appSHA}
	rec.Blocks[block] = b
	return rec
}

func (g *appRig) putEnvelope(t *testing.T, run, block string, data map[string]any) string {
	t.Helper()
	key := runner.OutputKey(run, block)
	raw, _ := json.Marshal(runner.Envelope{Block: block, RunID: run, State: mr.RunPassed, Data: data})
	g.s3.Objects[key] = string(raw)
	return key
}

func (g *appRig) putUnits(t *testing.T, key string, units []Unit) {
	t.Helper()
	raw, _ := json.Marshal(Snapshot{Units: units})
	g.s3.Objects[key] = string(raw)
}

// playApp does what the loader does: it reads the copy and writes the rows the app function returns.
func (g *appRig) playApp(t *testing.T, args map[string]string, fn func(rows []map[string]any) []map[string]any) appCopy {
	t.Helper()
	var cp appCopy
	if err := json.Unmarshal([]byte(g.s3.Objects[args["--in_key"]]), &cp); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(appOut{Rows: fn(cp.Units), Report: map[string]any{"auc": 0.99}})
	g.s3.Objects[args["--out_key"]] = string(raw)
	return cp
}

func customers(n int) []Unit {
	var out []Unit
	for i := range n {
		out = append(out, Unit{Key: fmt.Sprintf("1%04d", i), Score: float64(i) / float64(n), Rows: 1})
	}
	return out
}

func topBy(n int) func([]map[string]any) []map[string]any {
	return func(rows []map[string]any) []map[string]any {
		rows = slices.Clone(rows)
		slices.SortFunc(rows, func(a, b map[string]any) int { return cmpFloat(b["score"], a["score"]) })
		var out []map[string]any
		for i, r := range rows[:min(n, len(rows))] {
			out = append(out, map[string]any{"unitKey": r["unitKey"], "rank": float64(i + 1), "mine": "dropped"})
		}
		return out
	}
}

func cmpFloat(a, b any) int {
	x, y := a.(float64), b.(float64)
	switch {
	case x < y:
		return -1
	case x > y:
		return 1
	}
	return 0
}

func (g *appRig) prepareSelect(t *testing.T, in mr.FlowInput, carry map[string]string) runner.Response {
	t.Helper()
	prep, err := g.r.Handle(context.Background(), runner.Request{Op: runner.OpPrepare, Input: in, Block: mr.BlockSelect, Carry: carry})
	if err != nil || prep.Kind != runner.KindGlue || prep.Job != "ceap--block-app" || prep.Args["--sha256"] != appSHA || prep.Gate == nil {
		t.Fatalf("%+v %v", prep, err)
	}
	return prep
}

func TestASelectAppPicksFromAHashedCopyAndPassesTheContractCheck(t *testing.T) {
	g := newAppRig(t, "online_retail_full", mr.BlockSelect)
	rec := codeVersion(loadRecipe(t, "retail-repeat-buyers"), mr.BlockSelect)
	g.live(t, rec, nil)
	in := scoreRun(rec, "r-app", mr.ModeRun)
	g.putUnits(t, "executions/r-app/filter/kept.json", customers(20))
	carry := map[string]string{mr.BlockFilter: g.putEnvelope(t, "r-app", mr.BlockFilter, map[string]any{"kept": map[string]any{"snapshot": "executions/r-app/filter/kept.json"}})}
	prep := g.prepareSelect(t, in, carry)
	if strings.Contains(g.s3.Objects[prep.Args["--in_key"]], `"10019"`) || strings.Contains(g.s3.Objects[prep.Args["--in_key"]], `"arm"`) {
		t.Fatal("the app's copy carries a raw customer key or an arm")
	}
	cp := g.playApp(t, prep.Args, topBy(3))
	if len(cp.Units) != 20 || len(cp.Units[0]["unitKey"].(string)) != 24 {
		t.Fatalf("copy %+v", cp.Units[0])
	}
	res, err := g.r.Handle(context.Background(), runner.Request{Op: runner.OpCollect, Input: in, Block: mr.BlockSelect, Carry: carry})
	if err != nil {
		t.Fatal(err)
	}
	var env runner.Envelope
	_ = json.Unmarshal([]byte(g.s3.Objects[res.OutputKey]), &env)
	var snap Snapshot
	_ = json.Unmarshal([]byte(g.s3.Objects["executions/r-app/select/picked.json"]), &snap)
	if env.Source != mr.SourceCode || env.Counts.Out != 3 || len(snap.Units) != 3 || snap.Units[0].Key != "10019" || snap.Units[2].Rank != 3 {
		t.Fatalf("%+v %+v", env, snap.Units)
	}
	if about, _ := env.Data["app"].(map[string]any); about["droppedColumns"] != 3.0 {
		t.Fatalf("extra columns were not dropped: %+v", about)
	}
}

func TestASelectAppThatWritesAnArmFailsItsBlock(t *testing.T) {
	g := newAppRig(t, "online_retail_full", mr.BlockSelect)
	rec := codeVersion(loadRecipe(t, "retail-repeat-buyers"), mr.BlockSelect)
	g.live(t, rec, nil)
	in := scoreRun(rec, "r-arm", mr.ModeRun)
	g.putUnits(t, "executions/r-arm/filter/kept.json", customers(5))
	carry := map[string]string{mr.BlockFilter: g.putEnvelope(t, "r-arm", mr.BlockFilter, map[string]any{"kept": map[string]any{"snapshot": "executions/r-arm/filter/kept.json"}})}
	prep := g.prepareSelect(t, in, carry)
	g.playApp(t, prep.Args, func(rows []map[string]any) []map[string]any {
		return []map[string]any{{"unitKey": rows[0]["unitKey"], "arm": "holdout"}}
	})
	_, err := g.r.Handle(context.Background(), runner.Request{Op: runner.OpCollect, Input: in, Block: mr.BlockSelect, Carry: carry})
	var p *runner.BlockPermanent
	if !errors.As(err, &p) || !strings.Contains(p.Words, "no arm column") {
		t.Fatalf("%v", err)
	}
}

func TestABundleUploadedToAnotherFamilyNeverRuns(t *testing.T) {
	g := newAppRig(t, "other_family", mr.BlockSelect)
	rec := codeVersion(loadRecipe(t, "retail-repeat-buyers"), mr.BlockSelect)
	g.live(t, rec, nil)
	in := scoreRun(rec, "r-other", mr.ModeRun)
	g.putUnits(t, "executions/r-other/filter/kept.json", customers(5))
	carry := map[string]string{mr.BlockFilter: g.putEnvelope(t, "r-other", mr.BlockFilter, map[string]any{"kept": map[string]any{"snapshot": "executions/r-other/filter/kept.json"}})}
	if _, err := g.r.Handle(context.Background(), runner.Request{Op: runner.OpPrepare, Input: in, Block: mr.BlockSelect, Carry: carry}); err == nil || !strings.Contains(err.Error(), "was uploaded to online_retail_full") {
		t.Fatalf("%v", err)
	}
}

func TestAZoneHourSelectAppNeverSeesAHeldZone(t *testing.T) {
	g := newAppRig(t, "nyc_yellow", mr.BlockSelect)
	rec := codeVersion(loadRecipe(t, "nyc-yellow-busy-zone-hours"), mr.BlockSelect)
	s := mr.SelectSettings{Rule: mr.SelectTopN, N: 5}
	b := rec.Blocks[mr.BlockSelect]
	b.Settings, _ = json.Marshal(s)
	rec.Blocks[mr.BlockSelect] = b
	rec.Approve = mr.ApproveEveryRun
	g.live(t, rec, []mr.Pair{{Treated: "161", Held: "237"}})
	in := scoreRun(rec, "r-zone", mr.ModeRun)
	units := []Unit{{Key: "161#2016-06-02#8", Zone: "161", Day: "2016-06-02", Hour: 8, Score: 10}, {Key: "237#2016-06-02#8", Zone: "237", Day: "2016-06-02", Hour: 8, Score: 20}}
	g.putUnits(t, "executions/r-zone/filter/kept.json", units)
	g.putUnits(t, "executions/r-zone/filter/rejects.json", nil)
	carry := map[string]string{mr.BlockFilter: g.putEnvelope(t, "r-zone", mr.BlockFilter, map[string]any{"kept": map[string]any{"snapshot": "executions/r-zone/filter/kept.json"},
		"rejects": map[string]any{"snapshot": "executions/r-zone/filter/rejects.json"}})}
	prep := g.prepareSelect(t, in, carry)
	cp := g.playApp(t, prep.Args, topBy(5))
	if len(cp.Units) != 1 || cp.Units[0]["zone"] != "161" {
		t.Fatalf("the app saw %+v", cp.Units)
	}
}

func TestAPersonRecipeTakesNoCodeSend(t *testing.T) {
	rec := codeVersion(loadRecipe(t, "retail-repeat-buyers"), mr.BlockSend)
	if problems := mr.Check(rec, mr.Facts{Units: map[string][]string{mr.UnitCustomer: {"customerid"}}}); !slices.ContainsFunc(problems, func(p mr.Problem) bool { return strings.Contains(p.Reason, "takes no code send") }) {
		t.Fatalf("the save rules let a person recipe take a code send: %+v", problems)
	}
	newAppRig(t, "online_retail_full", mr.BlockSend)
	in := &runner.BlockInput{Block: mr.BlockSend, Recipe: rec, Version: rec.Blocks[mr.BlockSend]}
	if _, ok, err := swapBlock(context.Background(), in); ok || err == nil || !strings.Contains(err.Error(), "takes no code send") {
		t.Fatalf("ok %v err %v", ok, err)
	}
}

func TestTheHoldoutTestComparesTheAppsPicksWithTheDefaultsOnAPastRun(t *testing.T) {
	g := newAppRig(t, "online_retail_full", mr.BlockSelect)
	live := loadRecipe(t, "retail-repeat-buyers")
	sel := live.Blocks[mr.BlockSelect]
	sel.Settings, _ = json.Marshal(mr.SelectSettings{Rule: mr.SelectTopN, N: 5})
	live.Blocks[mr.BlockSelect] = sel
	g.live(t, live, nil)
	ctx := context.Background()
	g.putPastRun(t, live)
	g.lake.answer = func(string) ([][]string, error) {
		return [][]string{{"10000"}, {"10001"}, {"10002"}, {"10003"}, {"10004"}}, nil
	}
	proposed := codeVersion(live, mr.BlockSelect)
	if err := g.store.PutVersion(ctx, proposed, mr.Version{Version: 2, MadeBy: "owner", MadeHow: "app", From: 1}); err != nil {
		t.Fatal(err)
	}
	in := mr.FlowInput{RecipeID: live.RecipeID, Flow: mr.FlowExperiment, RecipeVersion: 2, RunID: "r-exp", Mode: mr.ModeRun}
	carry := map[string]string{mr.BlockSetup: g.putEnvelope(t, "r-exp", mr.BlockSetup, map[string]any{})}
	prep, err := g.r.Handle(ctx, runner.Request{Op: runner.OpPrepare, Input: in, Block: mr.BlockTrial, Carry: carry})
	if err != nil || prep.Job != "ceap--block-app" {
		t.Fatalf("%+v %v", prep, err)
	}
	g.playApp(t, prep.Args, func(rows []map[string]any) []map[string]any {
		var out []map[string]any
		for _, r := range rows[:5] {
			out = append(out, map[string]any{"unitKey": r["unitKey"]})
		}
		return out
	})
	res, err := g.r.Handle(ctx, runner.Request{Op: runner.OpCollect, Input: in, Block: mr.BlockTrial, Carry: carry})
	if err != nil {
		t.Fatal(err)
	}
	var env runner.Envelope
	_ = json.Unmarshal([]byte(g.s3.Objects[res.OutputKey]), &env)
	row := trialsOf(&env)
	if len(row) != 1 || row[0].Value != 1 || row[0].Live != 0 || row[0].GapLow <= 0 {
		t.Fatalf("%+v %s", row, env.Sentence)
	}
}

// putPastRun stores a passed practice score run of version 1 whose filter kept 20 customers.
func (g *appRig) putPastRun(t *testing.T, live mr.Recipe) {
	t.Helper()
	ctx := context.Background()
	past := mr.FlowInput{RecipeID: live.RecipeID, Flow: mr.FlowScore, RecipeVersion: 1, ModelVersion: 1, RunID: "r-past", Mode: mr.ModePractice, Origin: "2011-08-01"}
	if _, err := g.store.StartRun(ctx, past, mr.Pointer{RecipeVersion: 1, ModelVersion: 1}); err != nil {
		t.Fatal(err)
	}
	g.putUnits(t, "executions/r-past/filter/kept.json", customers(20))
	key := g.putEnvelope(t, "r-past", mr.BlockFilter, map[string]any{"kept": map[string]any{"snapshot": "executions/r-past/filter/kept.json"}})
	if err := errors.Join(g.store.SetBlock(ctx, past, mr.BlockFilter, mr.BlockState{State: mr.RunPassed, OutputKey: key}), g.store.FinishRun(ctx, past, mr.RunPassed, "")); err != nil {
		t.Fatal(err)
	}
}
