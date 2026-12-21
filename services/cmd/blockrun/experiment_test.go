package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

type recordingStarter struct{ started []mr.FlowInput }

func (s *recordingStarter) StartTrain(_ context.Context, in mr.FlowInput) error {
	s.started = append(s.started, in)
	return nil
}

func experimentRig(t *testing.T) (*trainRig, *recordingStarter) {
	t.Helper()
	g := newTrainRig(t, "retail-repeat-buyers")
	starter := &recordingStarter{}
	deps.starter = starter
	ctx := context.Background()
	g.putData(t, g.rec.Table, 2, 1067371)
	if err := g.store.PutModel(ctx, g.rec.RecipeID, mr.Model{Version: 1, RecipeVersion: 1, Ref: g.rec.RecipeID, Path: "models/x/1/", Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: g.rec.RecipeID, Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	proposed := g.rec
	proposed.Blocks = map[string]mr.Block{}
	for k, v := range g.rec.Blocks {
		proposed.Blocks[k] = v
	}
	proposed.Blocks[mr.BlockSelect] = mr.Block{Source: mr.SourceDefault, Version: 2, Settings: json.RawMessage(`{"rule":"top_n","n":80}`)}
	if err := g.store.PutVersion(ctx, proposed, mr.Version{Version: 2, MadeBy: "owner", MadeHow: "person", From: 1}); err != nil {
		t.Fatal(err)
	}
	return g, starter
}

func experimentInput(run string) mr.FlowInput {
	return mr.FlowInput{RecipeID: "retail-repeat-buyers", Flow: mr.FlowExperiment, RecipeVersion: 2, RunID: run, Mode: mr.ModeRun, Trigger: mr.TriggerManual}
}

func trialData(refused string, gaps ...float64) map[string]any {
	trials := []any{}
	for i, gap := range gaps {
		trials = append(trials, map[string]any{"trial": i + 1, "settings": map[string]any{"max_depth": 4 + i}, "metric": "calibration PR-AUC", "value": 0.31 + gap,
			"live": 0.30, "gapLow": gap, "costUsd": 0.05})
	}
	return map[string]any{"trials": trials, "costSoFar": 0.21, "refused": refused}
}

func TestAnExperimentRunsTrialsUnderTheCapAndPromotesTheBest(t *testing.T) {
	g, starter := experimentRig(t)
	g.glue[mr.BlockTrial] = trialData("", -0.01, 0.012, 0.004)
	got := g.train(t, experimentInput("x1"))
	if got.state != mr.RunPassed {
		t.Fatalf("%s %v", got.state, got.err)
	}
	setup := g.output(t, "x1", mr.BlockSetup)
	if setup.Data["capUsd"].(float64) != mr.ExperimentUSD || setup.Data["maxTrials"].(float64) != mr.ExperimentTrials || len(setup.Data["trialPlan"].([]any)) != 8 {
		t.Fatalf("setup %+v", setup.Data)
	}
	if changed := setup.Data["changedBlocks"].([]any); len(changed) != 1 || changed[0] != mr.BlockSelect {
		t.Fatalf("changed %+v", changed)
	}
	compare := g.output(t, "x1", mr.BlockCompare)
	if rows := compare.Data["rows"].([]any); len(rows) != 3 || rows[0].(map[string]any)["passed"] != false || rows[1].(map[string]any)["passed"] != true {
		t.Fatalf("compare %+v", compare.Data)
	}
	promote := g.output(t, "x1", mr.BlockPromote)
	if promote.Data["promoted"].(float64) != 3 || promote.Data["trial"].(float64) != 2 {
		t.Fatalf("promote %+v", promote.Data)
	}
	if len(starter.started) != 1 || starter.started[0].RecipeVersion != 3 || starter.started[0].Flow != mr.FlowTrain {
		t.Fatalf("started %+v", starter.started)
	}
	if v, err := g.store.GetVersion(context.Background(), g.rec.RecipeID, 3); err != nil || v.MadeHow != "experiment" || v.From != 1 {
		t.Fatalf("version %+v %v", v, err)
	}
}

func TestAnOverspendRefusesTheNextTrialAndNothingIsPromoted(t *testing.T) {
	g, starter := experimentRig(t)
	item := map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "DATASET#" + g.rec.Family}, "sk": &types.AttributeValueMemberS{Value: "OWNER"},
		"unit": &types.AttributeValueMemberS{Value: "u_team"}}
	unit := map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "UNIT#u_team"}, "sk": &types.AttributeValueMemberS{Value: "META"},
		"experimentUsd": &types.AttributeValueMemberN{Value: "0.05"}, "experimentTrials": &types.AttributeValueMemberN{Value: "3"}}
	for _, it := range []map[string]types.AttributeValue{item, unit} {
		if _, err := g.db.PutItem(context.Background(), &dynamodb.PutItemInput{TableName: aws.String("state"), Item: it}); err != nil {
			t.Fatal(err)
		}
	}
	g.glue[mr.BlockTrial] = trialData("trial 1 refused: 0.051 USD spent and the next costs about 0.020 USD; the cap is 0.05 USD")
	if got := g.train(t, experimentInput("x2")); got.state != mr.RunPassed {
		t.Fatalf("%s %v", got.state, got.err)
	}
	setup := g.output(t, "x2", mr.BlockSetup)
	if setup.Data["capUsd"].(float64) != 0.05 || setup.Data["maxTrials"].(float64) != 3 {
		t.Fatalf("team caps %+v", setup.Data)
	}
	promote := g.output(t, "x2", mr.BlockPromote)
	if promote.Data["promoted"] != nil || !strings.HasPrefix(promote.Data["reason"].(string), "no trial ran; trial 1 refused") || len(starter.started) != 0 {
		t.Fatalf("promote %+v", promote.Data)
	}
	if !strings.Contains(g.output(t, "x2", mr.BlockCompare).Sentence, "Trial 1 refused") {
		t.Fatal("compare says why the trials stopped")
	}
}

func TestSetupRefusesALiveVersionAndAnUnchangedOne(t *testing.T) {
	g, _ := experimentRig(t)
	in := experimentInput("x3")
	in.RecipeVersion = 1
	if got := g.train(t, in); got.state != mr.RunFailed || !strings.Contains(got.err.Error(), "already live") {
		t.Fatalf("%s %v", got.state, got.err)
	}
	if err := g.store.PutVersion(context.Background(), g.rec, mr.Version{Version: 4, MadeBy: "owner"}); err != nil {
		t.Fatal(err)
	}
	in.RecipeVersion, in.RunID = 4, "x4"
	if got := g.train(t, in); got.state != mr.RunFailed || !strings.Contains(got.err.Error(), "changes no block") {
		t.Fatalf("%s %v", got.state, got.err)
	}
}

func TestAForecastExperimentPlansOneTrialOfItsSettingsOnTheStoredDataVersion(t *testing.T) {
	g := newTrainRig(t, "nyc-yellow-busy-zone-hours")
	deps.starter = &recordingStarter{}
	ctx := context.Background()
	g.putData(t, g.rec.Table, 3, 1000)
	if err := g.store.PutModel(ctx, g.rec.RecipeID, mr.Model{Version: 1, RecipeVersion: 1, Ref: g.rec.RecipeID, Path: "models/x/1/", Passed: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := g.store.Move(ctx, mr.MoveRequest{RecipeID: g.rec.RecipeID, Kind: mr.MoveAccept, To: mr.Pointer{RecipeVersion: 1, ModelVersion: 1}, By: "owner"}); err != nil {
		t.Fatal(err)
	}
	proposed := g.rec
	proposed.Blocks = map[string]mr.Block{}
	for k, v := range g.rec.Blocks {
		proposed.Blocks[k] = v
	}
	f, _ := mr.Settings[mr.FeatureSettings](g.rec.Block(mr.BlockFeatures))
	raw, _ := json.Marshal(f)
	var settings map[string]any
	_ = json.Unmarshal(raw, &settings)
	settings["calendar"] = false
	raw, _ = json.Marshal(settings)
	proposed.Blocks[mr.BlockFeatures] = mr.Block{Source: mr.SourceDefault, Version: 2, Settings: raw}
	if err := g.store.PutVersion(ctx, proposed, mr.Version{Version: 2, MadeBy: "owner", MadeHow: "person", From: 1}); err != nil {
		t.Fatal(err)
	}
	g.glue[mr.BlockTrial] = map[string]any{"trials": []any{}, "costSoFar": 0.02, "refused": ""}
	in := experimentInput("xf")
	in.RecipeID = g.rec.RecipeID
	g.train(t, in)
	setup := g.output(t, "xf", mr.BlockSetup)
	if setup.Data["maxTrials"].(float64) != 1 || len(setup.Data["trialPlan"].([]any)) != 1 || setup.Data["dataVersion"].(float64) != 3 {
		t.Fatalf("setup %+v", setup.Data)
	}
	if !strings.Contains(setup.Data["trialPlan"].([]any)[0].(map[string]any)["change"].(string), "forecast settings") {
		t.Fatal(setup.Data["trialPlan"])
	}
}
