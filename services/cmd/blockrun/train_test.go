package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

type trainRig struct {
	r       *runner.Runner
	store   *mr.Store
	objects *recipetest.S3
	db      *recipetest.DB
	rec     mr.Recipe
	glue    map[string]map[string]any
}

func newTrainRig(t *testing.T, fixture string) *trainRig {
	t.Helper()
	db, objects := recipetest.NewDB(), &recipetest.S3{}
	store := mr.NewStore(db, objects, "state", "artifacts")
	depsOnce.Do(func() {})
	deps = &trainDeps{store: store, objects: objects, bucket: "artifacts", now: time.Now}
	r := runner.New(runner.Deps{Store: store, Objects: objects, Bucket: "artifacts", Metrics: &recipetest.Metrics{}, Stage: "dev", Handlers: Handlers()})
	raw, err := os.ReadFile("../../internal/models/modelrecipe/testdata/recipes/" + fixture + ".json")
	if err != nil {
		t.Fatal(err)
	}
	rec, err := mr.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutVersion(context.Background(), rec, mr.Version{Version: 1, MadeBy: "owner", MadeHow: "person"}); err != nil {
		t.Fatal(err)
	}
	g := &trainRig{r: r, store: store, objects: objects, db: db, rec: rec, glue: map[string]map[string]any{}}
	g.putData(t, rec.Table, 2, 34944)
	return g
}

func (g *trainRig) putData(t *testing.T, table string, version int, rows int64) {
	t.Helper()
	item := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "DATASET#" + table}, "sk": &types.AttributeValueMemberS{Value: fmt.Sprintf("VERSION#%06d", version)},
		"rowCount": &types.AttributeValueMemberN{Value: fmt.Sprint(rows)}, "table": &types.AttributeValueMemberS{Value: "ceap.ds_" + table},
	}
	if _, err := g.db.PutItem(context.Background(), &dynamodb.PutItemInput{TableName: aws.String("state"), Item: item}); err != nil {
		t.Fatal(err)
	}
}

type ran struct {
	state string
	carry map[string]string
	err   error
}

func (g *trainRig) train(t *testing.T, in mr.FlowInput) ran {
	t.Helper()
	ctx := context.Background()
	start, err := g.r.Handle(ctx, runner.Request{Op: runner.OpStart, Input: in, Execution: in.RunID})
	if err != nil {
		return ran{state: "refused", err: err}
	}
	carry := start.Carry
	for _, block := range start.Blocks[start.Start:] {
		prep, err := g.r.Handle(ctx, runner.Request{Op: runner.OpPrepare, Input: start.Input, Block: block, Carry: carry, Execution: in.RunID})
		if err != nil {
			return ran{state: mr.RunFailed, err: err}
		}
		var res runner.Response
		switch prep.Kind {
		case runner.KindCarried:
			carry = prep.Carry
			continue
		case runner.KindGlue:
			g.writeGlue(t, start.Input, block, prep.Carry)
			res, err = g.r.Handle(ctx, runner.Request{Op: runner.OpCollect, Input: start.Input, Block: block, Carry: prep.Carry, Execution: in.RunID})
		default:
			res, err = g.r.Handle(ctx, runner.Request{Op: runner.OpRun, Input: start.Input, Block: block, Carry: prep.Carry, Execution: in.RunID})
		}
		if err != nil {
			return ran{state: mr.RunFailed, err: err, carry: carry}
		}
		carry = res.Carry
		if res.Waiting != "" {
			if _, err := g.r.Handle(ctx, runner.Request{Op: runner.OpPark, Input: start.Input, Block: block, Execution: in.RunID, State: res.Waiting, Carry: carry}); err != nil {
				t.Fatal(err)
			}
			return ran{state: "parked", carry: carry}
		}
	}
	if _, err := g.r.Handle(ctx, runner.Request{Op: runner.OpFinish, Input: start.Input, Execution: in.RunID, State: mr.RunPassed, Carry: carry}); err != nil {
		t.Fatal(err)
	}
	return ran{state: mr.RunPassed, carry: carry}
}

func (g *trainRig) writeGlue(t *testing.T, in mr.FlowInput, block string, carry map[string]string) {
	t.Helper()
	c, _ := mr.ContractOf(block)
	env := runner.Envelope{Contract: c.Contract, RecipeID: in.RecipeID, RecipeVersion: in.RecipeVersion, ModelVersion: in.ModelVersion, Block: block, BlockVersion: 1,
		Source: mr.SourceDefault, RunID: in.RunID, StartedAt: "2026-12-21T12:00:00Z", EndedAt: "2026-12-21T12:05:00Z", State: mr.RunPassed, Carry: carry,
		Sentence: "glue " + block, Data: g.glue[block]}
	raw, _ := json.Marshal(env)
	in3 := &s3.PutObjectInput{Bucket: aws.String("artifacts"), Key: aws.String(runner.OutputKey(in.RunID, block)), Body: bytes.NewReader(raw)}
	if _, err := g.objects.PutObject(context.Background(), in3); err != nil {
		t.Fatal(err)
	}
}

func forecastMeasured(gain float64) map[string]any {
	band := func(g float64) map[string]any {
		return map[string]any{"gain": g, "wape": 0.2 * (1 - g), "baselineWape": 0.2}
	}
	return map[string]any{"kind": "forecast", "main": "rides", "folds": 8, "measures": map[string]any{
		"rides": map[string]any{"bands": map[string]any{"1-7": band(gain), "8-14": band(gain + 0.05)}, "method": "xgboost"},
		"speed": map[string]any{"bands": map[string]any{"1-7": band(0.21), "8-14": band(0.05)}, "method": "baseline"},
	}}
}

func (g *trainRig) setTrain(measured map[string]any, files ...string) {
	g.glue[mr.BlockTarget] = map[string]any{"examples": map[string]any{"table": "ds_nyc_yellow__cube", "snapshot": nil}, "horizonDays": 14}
	model := []any{}
	for _, f := range files {
		model = append(model, f)
	}
	g.glue[mr.BlockTrain] = map[string]any{"model": model, "measured": measured}
}

func trainInput(run string, version int) mr.FlowInput {
	return mr.FlowInput{RecipeID: "nyc-yellow-busy-zone-hours", Flow: mr.FlowTrain, RecipeVersion: version, RunID: run, Mode: mr.ModeRun, Trigger: mr.TriggerManual}
}

func (g *trainRig) output(t *testing.T, run, block string) runner.Envelope {
	t.Helper()
	var env runner.Envelope
	if err := json.Unmarshal([]byte(g.objects.Objects[runner.OutputKey(run, block)]), &env); err != nil {
		t.Fatal(err)
	}
	return env
}

func (g *trainRig) approve(t *testing.T, run string) {
	t.Helper()
	if err := g.store.ApproveRun(context.Background(), g.rec.RecipeID, mr.FlowTrain, run, "owner"); err != nil {
		t.Fatal(err)
	}
}

func TestATrainRunJudgesEveryMeasureAndWaitsForAcceptOnANewVersion(t *testing.T) {
	g := newTrainRig(t, "nyc-yellow-busy-zone-hours")
	g.setTrain(forecastMeasured(0.232), "models/nyc-yellow-busy-zone-hours/1/rides-1-7.json")
	got := g.train(t, trainInput("t1", 1))
	if got.state != "parked" {
		t.Fatalf("state %s: %v", got.state, got.err)
	}
	data := g.output(t, "t1", mr.BlockData)
	if data.Data["newModel"].(float64) != 1 || data.Data["rowCount"].(float64) != 34944 || data.Data["compiled"] == nil {
		t.Fatalf("data output %+v", data.Data)
	}
	checkForecastJudge(t, g.output(t, "t1", mr.BlockJudge))
	if m, err := g.store.GetModel(context.Background(), g.rec.RecipeID, 1); err != nil || !m.Passed || m.JudgeKey != runner.OutputKey("t1", mr.BlockJudge) {
		t.Fatalf("model %+v %v", m, err)
	}
	if _, err := g.store.GetLive(context.Background(), g.rec.RecipeID); !errors.Is(err, mr.ErrNotFound) {
		t.Fatalf("nothing moves before Accept: %v", err)
	}
	g.acceptRun(t, "t1")
	live, err := g.store.GetLive(context.Background(), g.rec.RecipeID)
	if err != nil || live.Champion.Version != 1 || live.RecipeVersion != 1 {
		t.Fatalf("live %+v %v", live, err)
	}
	if accept := g.output(t, "t1-accept", mr.BlockAccept); accept.Data["decision"] != decisionAccepted {
		t.Fatalf("accept %+v", accept.Data)
	}
}

func (g *trainRig) acceptRun(t *testing.T, run string) {
	t.Helper()
	g.approve(t, run)
	resumed := trainInput(run+"-accept", 1)
	resumed.Resume = &mr.Resume{RunID: run, Block: mr.BlockAccept}
	if got := g.train(t, resumed); got.state != mr.RunPassed {
		t.Fatalf("resume %s %v", got.state, got.err)
	}
}

func checkForecastJudge(t *testing.T, judge runner.Envelope) {
	t.Helper()
	metrics := judge.Data["metrics"].(map[string]any)
	rides, speed := metrics["rides"].(map[string]any), metrics["speed"].(map[string]any)
	if judge.Data["passed"] != true || rides["passed"] != true || speed["passed"] != false {
		t.Fatalf("judge %+v", judge.Data)
	}
	bands := speed["bands"].(map[string]any)
	if bands["8-14"].(map[string]any)["gain"].(float64) != 0.05 {
		t.Fatalf("every band gain is kept, got %+v", bands)
	}
	if !strings.Contains(judge.Sentence, "Speed uses last week's pattern") || !strings.Contains(judge.Sentence, "Off by 15% on rides") {
		t.Fatalf("judge words %q", judge.Sentence)
	}
}

func TestAFailedCheckKeepsTheChampionAndAPassAutoPromotesAndRollsBack(t *testing.T) {
	g := newTrainRig(t, "nyc-yellow-busy-zone-hours")
	ctx := context.Background()
	g.setTrain(forecastMeasured(0.2), "models/x/1/rides-1-7.json")
	g.train(t, trainInput("a1", 1))
	g.acceptRun(t, "a1")

	g.setTrain(forecastMeasured(0.04), "models/x/2/rides-1-7.json")
	if got := g.train(t, trainInput("a2", 1)); got.state != mr.RunPassed {
		t.Fatalf("a failed check still ends the run: %s %v", got.state, got.err)
	}
	if accept := g.output(t, "a2", mr.BlockAccept); accept.Data["decision"] != decisionKept || !strings.Contains(accept.Sentence, "champion stays model version 1") {
		t.Fatalf("accept %+v %q", accept.Data, accept.Sentence)
	}
	if live, _ := g.store.GetLive(ctx, g.rec.RecipeID); live.Champion.Version != 1 {
		t.Fatalf("champion moved on a failed check: %+v", live)
	}
	if champ := g.output(t, "a2", mr.BlockJudge).Data["championMetrics"].(map[string]any); champ["version"].(float64) != 1 || champ["metrics"] == nil {
		t.Fatalf("champion metrics %+v", champ)
	}

	g.setTrain(forecastMeasured(0.3), "models/x/3/rides-1-7.json")
	g.train(t, trainInput("a3", 1))
	if accept := g.output(t, "a3", mr.BlockAccept); accept.Data["decision"] != decisionAutoPromote || accept.Data["by"] != byAuto {
		t.Fatalf("accept %+v", accept.Data)
	}
	if live, _ := g.store.GetLive(ctx, g.rec.RecipeID); live.Champion.Version != 3 {
		t.Fatalf("auto-promotion: %+v", live)
	}
	moves, _ := g.store.Moves(ctx, g.rec.RecipeID, 0)
	if moves[0].Kind != mr.MoveAutoPromote || moves[0].From.ModelVersion != 1 || moves[0].BackupKey == "" {
		t.Fatalf("moves %+v", moves)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: g.rec.RecipeID, Kind: mr.MoveRollback, To: *moves[0].From, By: "owner", Reason: "roll back"}); err != nil {
		t.Fatal(err)
	}
	if live, _ := g.store.GetLive(ctx, g.rec.RecipeID); live.Champion.Version != 1 {
		t.Fatalf("rollback goes to the model it replaced: %+v", live)
	}
}

func TestJudgeBarsForEachPurpose(t *testing.T) {
	cases := []struct {
		name   string
		m      measured
		passed bool
		words  string
	}{
		{"segment", measured{Kind: mr.PurposeSegment, ARI: 0.86, Segments: 5}, true, "Groups stay the same in 86% of rows."},
		{"segment low", measured{Kind: mr.PurposeSegment, ARI: 0.7}, false, ""},
		{"rank", measured{Kind: mr.PurposeRank, Rank: map[string]float64{"k": 100, "gainAtBudget": 0.05, "valueAtBudget": 0.3, "championValue": 0.25, "calibration": 0.01}}, true, "At 100 a day it picks 30 right; the rule picks 25."},
		{"rank badly calibrated", measured{Kind: mr.PurposeRank, Rank: map[string]float64{"gainAtBudget": 0.05, "calibration": 0.09}}, false, ""},
		{"classify", measured{Kind: mr.PurposeClassify, Judge: map[string]any{"passed": true, "rare": false, "auc_low": 0.046, "auc": 0.792, "rule_auc": 0.722, "gain_at_top": 0.12, "calibration": 0.03}, Words: "AUC 0.792 vs rule 0.722"}, true,
			"It ranks 79 of 100 pairs the right way round against the rule's 72, and still beats the rule at the cautious end of its range (+0.046): passed; its top 10% holds 12% more of the outcome than a random 10%, and needs 10%: passed; the chances it gives match how often the outcome happened (calibration error 0.030, at most 0.05 allowed): passed."},
		{"classify rare", measured{Kind: mr.PurposeClassify, Judge: map[string]any{"passed": false, "rare": true, "pr_auc_low": -0.059}}, false, ""},
		{"refused", measured{Kind: mr.PurposeClassify, Refused: "the train window has 248 positives"}, false, "Not judged: the train window has 248 positives"},
	}
	for _, c := range cases {
		v := judgeMeasured(c.m, 0)
		if v.passed != c.passed || (c.words != "" && v.sentence != c.words) {
			t.Errorf("%s: %+v", c.name, v)
		}
	}
	if v := judgeMeasured(measured{Kind: mr.PurposeClassify, Judge: map[string]any{"rare": true, "pr_auc_low": -0.05}}, 0); v.gapLow != -0.05 || !strings.Contains(v.bar, "PR-AUC") {
		t.Fatalf("rare bar %+v", v)
	}
}

func TestDataRefusesATableWithNoRowsAndFeaturesNameTheBrainColumns(t *testing.T) {
	g := newTrainRig(t, "nyc-yellow-busy-zone-hours")
	g.putData(t, g.rec.Table, 3, 0)
	got := g.train(t, trainInput("d1", 1))
	if got.state != mr.RunFailed || !strings.Contains(got.err.Error(), "has no rows") {
		t.Fatalf("got %s %v", got.state, got.err)
	}
	if _, err := compiledOf(&runner.Envelope{Data: map[string]any{}}); err == nil {
		t.Fatal("no compiled recipe must fail")
	}
}
