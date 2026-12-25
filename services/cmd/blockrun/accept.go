package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const (
	decisionAutoPromote = "auto_promote"
	decisionWaiting     = "waiting"
	decisionAccepted    = "accepted"
	decisionKept        = "kept"
)

func modelRef(r mr.Recipe) string {
	t, _ := mr.Settings[mr.TrainSettings](r.Block(mr.BlockTrain))
	if t.Model != "" {
		return t.Model
	}
	return r.RecipeID
}

func intOf(v any) int {
	f, _ := v.(float64)
	return int(f)
}

func (d *trainDeps) trainedModel(ctx context.Context, b *runner.BlockInput, passed bool) (mr.Model, bool, error) {
	data, err := d.carried(ctx, b, mr.BlockData)
	if err != nil {
		return mr.Model{}, false, err
	}
	train, err := d.carried(ctx, b, mr.BlockTrain)
	if err != nil {
		return mr.Model{}, false, err
	}
	files, _ := train.Data["model"].([]any)
	path, _ := data.Data["modelPath"].(string)
	m := mr.Model{Version: intOf(data.Data["newModel"]), RecipeVersion: b.Flow.RecipeVersion, Ref: modelRef(b.Recipe), Path: path,
		JudgeKey: b.Carry[mr.BlockJudge], Passed: passed, TrainedAt: d.now().UTC(), Made: madeOf(train)}
	m.DataVersion = runDataVersion(ctx, m.Made, data, b.Flow.RecipeID)
	if m.Version == 0 || len(files) == 0 {
		return m, false, nil
	}
	if err := d.store.PutModel(ctx, b.Flow.RecipeID, m); err != nil && !errors.Is(err, mr.ErrExists) {
		return mr.Model{}, false, err
	}
	if err := d.store.RecordLineage(ctx, b.Recipe, m); err != nil {
		return mr.Model{}, false, err
	}
	return m, true, nil
}

func (d *trainDeps) runAccept(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	passed, _ := b.Main.Data["passed"].(bool)
	m, stored, err := d.trainedModel(ctx, b, passed)
	if err != nil {
		return runner.Output{}, err
	}
	side, err := b.Side("live")
	if err != nil {
		return runner.Output{}, err
	}
	live, hasLive := side.(mr.Live)
	if !passed || !stored {
		return keep(live, hasLive, m), nil
	}
	if hasLive && live.RecipeVersion == b.Flow.RecipeVersion {
		return d.move(ctx, b, mr.MoveAutoPromote, m, byAuto, "the accepted, unchanged recipe version passed its bar again", decisionAutoPromote)
	}
	approval, err := b.Side("approval")
	if err != nil {
		return runner.Output{}, err
	}
	a, ok := approval.(*mr.Approval)
	if !ok {
		words := fmt.Sprintf("Model version %d passed its bar on recipe version %d. Waiting for your Accept.", m.Version, b.Flow.RecipeVersion)
		return runner.Output{State: runner.StateWaitingAccept, Data: map[string]any{"decision": decisionWaiting, "by": "", "model": m.Version}, Sentence: words}, nil
	}
	return d.move(ctx, b, mr.MoveAccept, m, a.By, "accepted on the recipe page", decisionAccepted)
}

func keep(live mr.Live, hasLive bool, m mr.Model) runner.Output {
	words := "The check failed, so there is still no champion: the recipe uses its rule or baseline."
	if hasLive && live.Champion.Version > 0 {
		words = fmt.Sprintf("The check failed, so the champion stays model version %d.", live.Champion.Version)
	}
	return runner.Output{Data: map[string]any{"decision": decisionKept, "by": "rule", "model": m.Version}, Sentence: words}
}

func (d *trainDeps) move(ctx context.Context, b *runner.BlockInput, kind string, m mr.Model, by, reason, decision string) (runner.Output, error) {
	rec, err := d.store.Move(ctx, mr.MoveRequest{RecipeID: b.Flow.RecipeID, Kind: kind, To: mr.Pointer{RecipeVersion: b.Flow.RecipeVersion, ModelVersion: m.Version}, By: by, Reason: reason})
	if errors.Is(err, mr.ErrMoved) {
		return runner.Output{}, &runner.BlockTransient{Words: err.Error()}
	}
	if err != nil {
		return runner.Output{}, permanent("%v", err)
	}
	words := fmt.Sprintf("Model version %d is the champion now: %s.", m.Version, reason)
	return runner.Output{Data: map[string]any{"decision": decision, "by": by, "move": rec.BackupKey, "model": m.Version}, Sentence: words}, nil
}

// runDataVersion is the data version a model learned from: the one its made record names, else the one its run's data
// block read, whichever path trained it. With neither it stays not recorded, and the log says why.
func runDataVersion(ctx context.Context, made mr.Made, data *runner.Envelope, recipeID string) int {
	if made.DataVersion > 0 {
		return made.DataVersion
	}
	if v := intOf(data.Data["dataVersion"]); v > 0 {
		return v
	}
	slog.WarnContext(ctx, "the model's data version is not recorded: neither its made record nor its run's data block names one", "recipe", recipeID)
	return 0
}

// madeOf is how the train output says the version was made, with its card: its made record, else what the judge step
// recorded of its winner; a train output with neither records none.
func madeOf(train *runner.Envelope) mr.Made {
	var m mr.Made
	raw, err := json.Marshal(train.Data["made"])
	if err != nil || string(raw) == "null" {
		judged, _ := mr.MadeFromJudged(train.Data)
		return judged
	}
	if json.Unmarshal(raw, &m) != nil {
		return mr.Made{}
	}
	return m
}
