package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/oklog/ulid/v2"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const (
	recipeTrialJob = "recipe-trial"
	trialMinutes   = 30
)

type flowStarter interface {
	StartTrain(ctx context.Context, in mr.FlowInput) error
}

type sfnStarter struct{}

func (sfnStarter) StartTrain(ctx context.Context, in mr.FlowInput) error {
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return err
	}
	arn := os.Getenv("CEAP_RECIPE_TRAIN_MACHINE")
	if arn == "" {
		return permanent("CEAP_RECIPE_TRAIN_MACHINE names no train flow")
	}
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = sfn.NewFromConfig(cfg).StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(arn), Name: aws.String(in.RunID), Input: aws.String(string(body))})
	return err
}

func setupHandler() runner.Handler   { return lambdaHandler((*trainDeps).runSetup) }
func compareHandler() runner.Handler { return lambdaHandler((*trainDeps).runCompare) }
func promoteHandler() runner.Handler { return lambdaHandler((*trainDeps).runPromote) }

func trialHandler() runner.Handler {
	return runner.Handler{Kind: runner.KindGlue, Job: fmt.Sprintf("ceap-%s-%s", os.Getenv("CEAP_STAGE"), recipeTrialJob), USD: mr.ExperimentUSD, Minutes: trialMinutes}
}

func changedBlocks(proposed, live mr.Recipe) []string {
	out := []string{}
	names := map[string]bool{}
	for n := range proposed.Blocks {
		names[n] = true
	}
	for n := range live.Blocks {
		names[n] = true
	}
	for n := range names {
		a, _ := json.Marshal(proposed.Blocks[n])
		b, _ := json.Marshal(live.Blocks[n])
		if !bytes.Equal(a, b) {
			out = append(out, n)
		}
	}
	sort.Strings(out)
	return out
}

func (d *trainDeps) liveRecipe(ctx context.Context, b *runner.BlockInput) (mr.Live, mr.Recipe, error) {
	side, err := b.Side("live")
	if err != nil {
		return mr.Live{}, mr.Recipe{}, err
	}
	live, ok := side.(mr.Live)
	if !ok {
		return mr.Live{}, mr.Recipe{}, permanent("an experiment compares a proposal with the live version, and this recipe has none")
	}
	v, err := d.store.GetVersion(ctx, b.Flow.RecipeID, live.RecipeVersion)
	if err != nil {
		return mr.Live{}, mr.Recipe{}, err
	}
	r, err := v.Recipe()
	return live, r, err
}

func (d *trainDeps) runSetup(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	live, current, err := d.liveRecipe(ctx, b)
	if err != nil {
		return runner.Output{}, err
	}
	if live.RecipeVersion == b.Flow.RecipeVersion {
		return runner.Output{}, permanent("version %d is already live; an experiment needs a proposed version", live.RecipeVersion)
	}
	changed := changedBlocks(b.Recipe, current)
	if len(changed) == 0 {
		return runner.Output{}, permanent("version %d changes no block of the live version %d", b.Flow.RecipeVersion, live.RecipeVersion)
	}
	proposed, errP := mr.Compile(b.Recipe)
	now, errL := mr.Compile(current)
	if err := errors.Join(errP, errL); err != nil {
		return runner.Output{}, permanent("%v", err)
	}
	caps, err := d.store.ExperimentCaps(ctx, b.Recipe.Family)
	if err != nil {
		return runner.Output{}, err
	}
	cost, err := d.store.OpenExperiment(ctx, b.Flow.RunID, caps.USD)
	if err != nil {
		return runner.Output{}, err
	}
	plan, dataVersion, appTrial, err := d.plannedTrials(ctx, b.Recipe, current, proposed, &caps, b.Flow.RecipeVersion)
	if err != nil {
		return runner.Output{}, err
	}
	raw, _ := json.Marshal(b.Recipe)
	var recipe map[string]any
	_ = json.Unmarshal(raw, &recipe)
	out := map[string]any{"proposed": recipe, "changedBlocks": changed, "trialPlan": plan, "compiledProposed": proposed, "compiledLive": now,
		"liveVersion": live.RecipeVersion, "capUsd": cost.CapUSD, "costSoFar": cost.CostUSD, "maxTrials": caps.Trials, "liveParams": d.championParams(ctx, b.Flow.RecipeID, live), "dataVersion": dataVersion}
	if appTrial != nil {
		out["app"] = appTrial
	}
	words := fmt.Sprintf("Version %d changes %s; up to %d trials under %.3f USD, %.3f USD spent so far.", b.Flow.RecipeVersion, strings.Join(changed, ", "),
		caps.Trials, cost.CapUSD, cost.CostUSD)
	return runner.Output{Data: out, Sentence: words}, nil
}

// plannedTrials are the trials of the setup: one trial of the app when the proposal swaps in a code block, else the
// trial plan of its settings.
func (d *trainDeps) plannedTrials(ctx context.Context, r, current mr.Recipe, proposed mr.Compiled, caps *mr.Caps, version int) (
	plan []map[string]any, dataVersion int, appTrial map[string]any, err error) {
	if block := swappedCode(r, current); block != "" {
		caps.Trials = 1
		plan, appTrial, err = appTrialPlan(ctx, r, block)
		return plan, 0, appTrial, err
	}
	plan, dataVersion, err = d.trialPlan(ctx, proposed, caps, version)
	return plan, dataVersion, nil, err
}

// trialPlan lists the trials: one XGBoost setting of the search each, or for a forecast one trial of the proposed
// forecast settings on the table's stored data version.
func (d *trainDeps) trialPlan(ctx context.Context, proposed mr.Compiled, caps *mr.Caps, version int) (plan []map[string]any, dataVersion int, err error) {
	if proposed.Forecast == nil {
		for i := range caps.Trials {
			plan = append(plan, map[string]any{"trial": i + 1, "change": fmt.Sprintf("XGBoost setting %d of the search, on version %d's blocks", i+1, version)})
		}
		return plan, 0, nil
	}
	data, err := d.store.LatestData(ctx, proposed.Forecast.Table)
	if err != nil {
		return nil, 0, permanent("the table %s has no stored data version", proposed.Forecast.Table)
	}
	caps.Trials = 1
	return []map[string]any{{"trial": 1, "change": fmt.Sprintf("version %d's forecast settings against the live ones, on the same folds", version)}}, data.Version, nil
}

func (d *trainDeps) championParams(ctx context.Context, recipeID string, live mr.Live) map[string]any {
	m, err := d.store.GetModel(ctx, recipeID, live.Champion.Version)
	if err != nil || m.JudgeKey == "" {
		return nil
	}
	env, err := d.readEnvelope(ctx, strings.TrimSuffix(m.JudgeKey, mr.BlockJudge+"/output.json")+mr.BlockTrain+"/output.json")
	if err != nil {
		return nil
	}
	params, _ := env.Data["params"].(map[string]any)
	if params == nil {
		return nil
	}
	out := map[string]any{}
	for k, v := range params {
		if k != "objective" && k != "tree_method" && k != "eval_metric" && k != "seed" {
			out[k] = v
		}
	}
	return out
}

type trialRow struct {
	Trial    int            `json:"trial"`
	Settings map[string]any `json:"settings"`
	Metric   string         `json:"metric"`
	Value    float64        `json:"value"`
	Live     float64        `json:"live"`
	GapLow   float64        `json:"gapLow"`
	CostUSD  float64        `json:"costUsd"`
}

func trialsOf(env *runner.Envelope) []trialRow {
	raw, _ := json.Marshal(env.Data["trials"])
	var rows []trialRow
	_ = json.Unmarshal(raw, &rows)
	return rows
}

func (d *trainDeps) runCompare(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if _, err := b.Side("champion"); err != nil {
		return runner.Output{}, err
	}
	cost, err := d.store.AddExperimentCost(ctx, b.Flow.RunID, b.Main.CostUSD)
	if err != nil {
		return runner.Output{}, err
	}
	rows := []map[string]any{}
	passed := 0
	for _, t := range trialsOf(b.Main) {
		ok := t.GapLow > 0
		if ok {
			passed++
		}
		rows = append(rows, map[string]any{"trial": t.Trial, "settings": t.Settings, "metric": t.Metric, "value": t.Value, "live": t.Live,
			"gap": t.Value - t.Live, "gapLow": t.GapLow, "passed": ok})
	}
	refused, _ := b.Main.Data["refused"].(string)
	words := fmt.Sprintf("%d of %d trials beat the live setting on the same rows; the experiment has spent %.3f of %.3f USD.", passed, len(rows), cost.CostUSD, cost.CapUSD)
	if refused != "" {
		words += " " + capitalize(refused) + "."
	}
	return runner.Output{Data: map[string]any{"rows": rows, "refused": refused, "costSoFar": cost.CostUSD, "capUsd": cost.CapUSD}, Sentence: words}, nil
}

func (d *trainDeps) runPromote(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	live, _, err := d.liveRecipe(ctx, b)
	if err != nil {
		return runner.Output{}, err
	}
	best, found := bestRow(b.Main)
	if !found {
		reason := "no trial beat the live setting: the lower bound of every gap is at or below 0"
		if rows, _ := b.Main.Data["rows"].([]any); len(rows) == 0 {
			reason = "no trial ran"
		}
		if refused, _ := b.Main.Data["refused"].(string); refused != "" {
			reason += "; " + refused
		}
		return runner.Output{Data: map[string]any{"promoted": nil, "reason": reason}, Sentence: "Nothing was promoted: " + reason + "."}, nil
	}
	n, err := d.store.NextVersion(ctx, b.Flow.RecipeID)
	if err != nil {
		return runner.Output{}, err
	}
	if err := d.store.PutVersion(ctx, b.Recipe, mr.Version{Version: n, MadeBy: "experiment " + b.Flow.RunID, MadeHow: "experiment", From: live.RecipeVersion}); err != nil {
		return runner.Output{}, err
	}
	run := "r-" + strings.ToLower(ulid.Make().String())
	in := mr.FlowInput{RecipeID: b.Flow.RecipeID, Flow: mr.FlowTrain, RecipeVersion: n, RunID: run, Mode: mr.ModeRun, Trigger: mr.TriggerManual}
	if err := d.starter.StartTrain(ctx, in); err != nil {
		return runner.Output{}, &runner.BlockTransient{Words: "start the train flow: " + err.Error()}
	}
	reason := fmt.Sprintf("trial %d beat the live setting (gap low %+.4f); version %d trains on the full window in run %s and its champion waits for Accept",
		intOf(best["trial"]), best["gapLow"], n, run)
	return runner.Output{Data: map[string]any{"promoted": n, "reason": reason, "trainRun": run, "trial": best["trial"]}, Sentence: capitalize(reason) + "."}, nil
}

func bestRow(env *runner.Envelope) (map[string]any, bool) {
	rows, _ := env.Data["rows"].([]any)
	var best map[string]any
	for _, r := range rows {
		row, _ := r.(map[string]any)
		if ok, _ := row["passed"].(bool); !ok {
			continue
		}
		if best == nil || number(row["gapLow"]) > number(best["gapLow"]) {
			best = row
		}
	}
	return best, best != nil
}
