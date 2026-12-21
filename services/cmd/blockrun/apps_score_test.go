package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func TestTheScoreContractCheck(t *testing.T) {
	known := map[string]string{"h1": "c1", "h2": "c2"}
	got, dropped, err := CheckScoreRows([]map[string]any{{"unitKey": "h1", "score": 0.2, "why": "x"}, {"unitKey": "h2", "score": 0.9}}, known, mr.PurposeClassify)
	if err != nil || got["c1"] != 0.2 || got["c2"] != 0.9 || dropped != 1 {
		t.Fatalf("%v %d %v", got, dropped, err)
	}
	for name, rows := range map[string][]map[string]any{
		"every unit":       {{"unitKey": "h1", "score": 0.2}},
		"no arm column":    {{"unitKey": "h1", "score": 0.2, "arm": "treated"}, {"unitKey": "h2", "score": 0.1}},
		"a chance":         {{"unitKey": "h1", "score": 1.5}, {"unitKey": "h2", "score": 0.1}},
		"a number":         {{"unitKey": "h1", "score": "high"}, {"unitKey": "h2", "score": 0.1}},
		"not in the input": {{"unitKey": "raw-customer-id", "score": 0.2}, {"unitKey": "h2", "score": 0.1}},
		"twice":            {{"unitKey": "h1", "score": 0.2}, {"unitKey": "h1", "score": 0.1}},
		"no list":          nil,
	} {
		if _, _, err := CheckScoreRows(rows, known, mr.PurposeClassify); err == nil {
			t.Errorf("%s: passed the contract check", name)
		}
	}
	if _, _, err := CheckScoreRows([]map[string]any{{"unitKey": "h1", "score": 7.0}, {"unitKey": "h2", "score": -2.0}}, known, mr.PurposeRank); err != nil {
		t.Fatalf("a rank score is any number: %v", err)
	}
}

// scoreLake answers the champion's scores of n customers, the column list of its feature table and each customer's
// latest-order features, with a label column the copy must leave out.
func scoreLake(n int) func(string) ([][]string, error) {
	return func(q string) ([][]string, error) {
		var rows [][]string
		switch {
		case isQuery(q, "information_schema.columns"):
			return [][]string{{"entity_key", "varchar"}, {"label", "integer"}, {"past_orders", "double"}, {"price", "double"}, {"split", "varchar"}}, nil
		case isQuery(q, `"brain_online_retail_full_repurchase" f`):
			for i := range n {
				rows = append(rows, []string{fmt.Sprintf("1%04d", i), fmt.Sprint(n - i), "4.5"})
			}
		case isQuery(q, "max(s.chance)"):
			for i := range n {
				rows = append(rows, []string{fmt.Sprintf("1%04d", i), fmt.Sprint(float64(i) / float64(n))})
			}
		}
		return rows, nil
	}
}

func (g *appRig) prepareScore(t *testing.T, run string) (mr.FlowInput, runner.Response) {
	t.Helper()
	rec := codeVersion(loadRecipe(t, "retail-repeat-buyers"), mr.BlockScore)
	g.live(t, rec, nil)
	in := scoreRun(rec, run, mr.ModeRun)
	prep, err := g.r.Handle(context.Background(), runner.Request{Op: runner.OpPrepare, Input: in, Block: mr.BlockScore, Carry: map[string]string{}})
	if err != nil || prep.Kind != runner.KindGlue || prep.Job != "ceap--block-app" {
		t.Fatalf("%+v %v", prep, err)
	}
	return in, prep
}

func (g *appRig) collect(in mr.FlowInput, block string) (runner.Envelope, error) {
	res, err := g.r.Handle(context.Background(), runner.Request{Op: runner.OpCollect, Input: in, Block: block, Carry: map[string]string{}})
	var env runner.Envelope
	if err == nil {
		_ = json.Unmarshal([]byte(g.s3.Objects[res.OutputKey]), &env)
	}
	return env, err
}

func TestAScoreAppScoresAHashedCopyOfTheFeaturesAndPassesTheContractCheck(t *testing.T) {
	g := newAppRig(t, "online_retail_full", mr.BlockScore)
	g.lake.answer = scoreLake(10)
	in, prep := g.prepareScore(t, "r-score")
	copyText := g.s3.Objects[prep.Args["--in_key"]]
	if strings.Contains(copyText, `"10009"`) || strings.Contains(copyText, `"label"`) || strings.Contains(copyText, `"split"`) || !strings.Contains(copyText, `"past_orders"`) {
		t.Fatalf("the copy carries a raw key or the label, or no features: %s", copyText[:min(400, len(copyText))])
	}
	g.playApp(t, prep.Args, func(rows []map[string]any) []map[string]any {
		var out []map[string]any
		for _, r := range rows {
			f := r["features"].(map[string]any)
			out = append(out, map[string]any{"unitKey": r["unitKey"], "score": f["past_orders"].(float64) / 10})
		}
		return out
	})
	env, err := g.collect(in, mr.BlockScore)
	if err != nil {
		t.Fatal(err)
	}
	var snap Snapshot
	_ = json.Unmarshal([]byte(g.s3.Objects["executions/r-score/score/scores.json"]), &snap)
	if env.Source != mr.SourceCode || env.Counts.Out != 10 || len(snap.Units) != 10 || snap.Units[0].Key != "10000" || snap.Units[0].Score != 1 || snap.Units[0].Features != nil {
		t.Fatalf("%+v %+v", env, snap.Units[:min(1, len(snap.Units))])
	}
}

func TestAScoreAppThatSkipsAUnitOrWritesAnArmFailsItsBlock(t *testing.T) {
	g := newAppRig(t, "online_retail_full", mr.BlockScore)
	g.lake.answer = scoreLake(3)
	in, prep := g.prepareScore(t, "r-bad")
	for want, fn := range map[string]func([]map[string]any) []map[string]any{
		"scores every unit": func(rows []map[string]any) []map[string]any {
			return []map[string]any{{"unitKey": rows[0]["unitKey"], "score": 0.5}}
		},
		"no holdout column": func(rows []map[string]any) []map[string]any {
			var out []map[string]any
			for _, r := range rows {
				out = append(out, map[string]any{"unitKey": r["unitKey"], "score": 0.5, "holdout": false})
			}
			return out
		},
	} {
		g.playApp(t, prep.Args, fn)
		_, err := g.collect(in, mr.BlockScore)
		var p *runner.BlockPermanent
		if !errors.As(err, &p) || !strings.Contains(p.Words, want) {
			t.Fatalf("%s: %v", want, err)
		}
	}
}

func TestAForecastTakesNoCodeScoreOrFeatures(t *testing.T) {
	newAppRig(t, "nyc_yellow", mr.BlockScore, mr.BlockFeatures)
	for _, block := range []string{mr.BlockScore, mr.BlockFeatures} {
		rec := codeVersion(loadRecipe(t, "nyc-yellow-busy-zone-hours"), block)
		in := &runner.BlockInput{Block: block, Recipe: rec, Version: rec.Blocks[block]}
		if _, ok, err := swapBlock(context.Background(), in); ok || err == nil || !strings.Contains(err.Error(), "forecast") {
			t.Fatalf("%s: ok %v err %v", block, ok, err)
		}
	}
}

func TestTheScoreHoldoutPicksWithTheLiveSelectFromTheAppsScores(t *testing.T) {
	g := newAppRig(t, "online_retail_full", mr.BlockScore)
	ctx := context.Background()
	live := g.scoreHoldoutCase(t)
	in := mr.FlowInput{RecipeID: live.RecipeID, Flow: mr.FlowExperiment, RecipeVersion: 2, RunID: "r-sexp", Mode: mr.ModeRun}
	carry := map[string]string{mr.BlockSetup: g.putEnvelope(t, "r-sexp", mr.BlockSetup, map[string]any{})}
	prep, err := g.r.Handle(ctx, runner.Request{Op: runner.OpPrepare, Input: in, Block: mr.BlockTrial, Carry: carry})
	if err != nil || prep.Job != "ceap--block-app" {
		t.Fatalf("%+v %v", prep, err)
	}
	g.playApp(t, prep.Args, func(rows []map[string]any) []map[string]any {
		var out []map[string]any
		for _, r := range rows {
			out = append(out, map[string]any{"unitKey": r["unitKey"], "score": r["features"].(map[string]any)["past_orders"].(float64) / 100})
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
	if len(row) != 1 || row[0].Value != 1 || row[0].Live != 0 || row[0].GapLow <= 0 || row[0].Settings["block"] != mr.BlockScore || !strings.Contains(env.Sentence, "score contract") {
		t.Fatalf("%+v %s", row, env.Sentence)
	}
}

func TestAFeaturesAppNamesItsPinnedBundleForTheRecipeJob(t *testing.T) {
	g := newAppRig(t, "online_retail_full", mr.BlockFeatures)
	rec := codeVersion(loadRecipe(t, "retail-repeat-buyers"), mr.BlockFeatures)
	in := &runner.BlockInput{Block: mr.BlockFeatures, Recipe: rec, Version: rec.Blocks[mr.BlockFeatures]}
	h, ok, err := swapBlock(context.Background(), in)
	if err != nil || !ok || h.Kind != runner.KindLambda {
		t.Fatalf("%+v %v %v", h, ok, err)
	}
	plan, app, err := appTrialPlan(context.Background(), rec, mr.BlockFeatures)
	if err != nil || app["sha256"] != appSHA || app["entry"] != "features/job.py" || len(plan) != 1 {
		t.Fatalf("%+v %+v %v", plan, app, err)
	}
	if words := plan[0]["change"].(string); strings.Contains(words, "setting 1 of the search") || !strings.Contains(words, "top-select") {
		t.Fatalf("the trial plan says %q", words)
	}
	_ = g
}

func TestTheTrialPlanOfASelectOrScoreAppNamesTheApp(t *testing.T) {
	newAppRig(t, "online_retail_full", mr.BlockSelect, mr.BlockScore)
	for _, block := range []string{mr.BlockSelect, mr.BlockScore} {
		plan, app, err := appTrialPlan(context.Background(), codeVersion(loadRecipe(t, "retail-repeat-buyers"), block), block)
		if err != nil || app != nil || len(plan) != 1 {
			t.Fatalf("%s: %+v %v", block, plan, err)
		}
		if words := plan[0]["change"].(string); strings.Contains(words, "XGBoost setting") || !strings.Contains(words, "top-select") {
			t.Fatalf("%s: %q", block, words)
		}
	}
}

func TestASendAppsMessagesRideOnTheTreatedRows(t *testing.T) {
	u := Unit{Key: "161#2016-06-02#8", Zone: "161", Arm: mr.ArmTreated, Reason: "busy", Message: "Busy hour ahead in your zone"}
	rec := loadRecipe(t, "nyc-yellow-busy-zone-hours")
	p := recipePending(&runner.BlockInput{Recipe: rec, Flow: mr.FlowInput{RecipeVersion: 1}}, mr.CompileProgram(rec), "route", "run-1", u)
	var v map[string]string
	if err := json.Unmarshal([]byte(p.Action.Value), &v); err != nil || v["message"] != u.Message || v["reason"] != "busy" {
		t.Fatalf("%s %v", p.Action.Value, err)
	}
	u.Message = ""
	if p := recipePending(&runner.BlockInput{Recipe: rec}, mr.CompileProgram(rec), "route", "run-1", u); strings.Contains(p.Action.Value, "message") {
		t.Fatalf("a default send carries a message: %s", p.Action.Value)
	}
}

// scoreHoldoutCase is a live top-5 retail recipe with a past practice run, 20 customers whose features rank them the
// other way round from their default scores, the first five of whom ordered again, and a proposed code score.
func (g *appRig) scoreHoldoutCase(t *testing.T) mr.Recipe {
	t.Helper()
	live := loadRecipe(t, "retail-repeat-buyers")
	sel := live.Blocks[mr.BlockSelect]
	sel.Settings, _ = json.Marshal(mr.SelectSettings{Rule: mr.SelectTopN, N: 5})
	live.Blocks[mr.BlockSelect] = sel
	g.live(t, live, nil)
	g.putPastRun(t, live)
	features := scoreLake(20)
	g.lake.answer = func(q string) ([][]string, error) {
		if isQuery(q, "information_schema") || isQuery(q, `"brain_`) {
			return features(q)
		}
		return [][]string{{"10000"}, {"10001"}, {"10002"}, {"10003"}, {"10004"}}, nil
	}
	proposed := codeVersion(live, mr.BlockScore)
	if err := g.store.PutVersion(context.Background(), proposed, mr.Version{Version: 2, MadeBy: "owner", MadeHow: "app", From: 1}); err != nil {
		t.Fatal(err)
	}
	if got := swappedCode(proposed, live); got != mr.BlockScore {
		t.Fatalf("swapped %q", got)
	}
	return live
}
