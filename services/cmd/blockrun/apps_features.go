package main

import (
	"context"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

// featuresAppHandler runs the features block of a recipe whose features come from a code app: CEAP's own features
// block names the default columns and the pinned app, and the recipe job runs the app on a hashed copy of the
// default feature rows before it marks the target, so the leak check and the later-window judge read its columns.
func featuresAppHandler(ctx context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	if in.Recipe.Purpose != mr.PurposeClassify {
		return runner.Handler{}, false, permanent("a code features app fills classify recipes; a %s recipe takes CEAP's features", in.Recipe.Purpose)
	}
	b, ba, err := readBundle(ctx, in.Recipe, mr.BlockFeatures, in.Version.App)
	if err != nil {
		return runner.Handler{}, false, err
	}
	h := featuresHandler()
	run := h.Run
	h.Run = func(ctx context.Context, in *runner.BlockInput) (runner.Output, error) {
		out, err := run(ctx, in)
		if err != nil {
			return out, err
		}
		out.Data["app"] = featuresApp(b, ba)
		out.Sentence += " The app " + b.App + " adds its own columns to these, built in the target step on a hashed copy."
		return out, nil
	}
	return h, true, nil
}

// featuresApp is what the recipe job needs to run a features app: the pinned bundle, its entry and its cost rate.
func featuresApp(b app.BlockBundle, ba app.BlockApp) map[string]any {
	return map[string]any{"block": mr.BlockFeatures, "app": b.App, "sha256": b.SHA256, "entry": ba.Entry, "rowsPerWorkerSecond": ba.Cost.RowsPerWorkerSecond}
}

// appTrialPlan is the one trial of an experiment whose proposal swaps in a code block, in the words of what it
// compares; for a features app it also names the app the trial job runs.
func appTrialPlan(ctx context.Context, proposed mr.Recipe, block string) (plan []map[string]any, trial map[string]any, err error) {
	if err := ensureReady(ctx); err != nil {
		return nil, nil, err
	}
	b, ba, err := readBundle(ctx, proposed, block, proposed.Block(block).App)
	if err != nil {
		return nil, nil, err
	}
	var change string
	switch block {
	case mr.BlockSelect:
		change = "the app " + b.App + "'s picks against the live select's, on the units the newest past practice run kept"
	case mr.BlockScore:
		change = "the live select's picks from the app " + b.App + "'s scores against its picks from the live scores, on the units the newest past practice run kept"
	default:
		change = "the live features plus the app " + b.App + "'s columns against the live features, with the live XGBoost setting, on the same rows"
		trial = featuresApp(b, ba)
	}
	return []map[string]any{{"trial": 1, "change": change}}, trial, nil
}
