package main

import (
	"context"
	"fmt"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func storeHandler() runner.Handler { return runner.Handler{Kind: runner.KindLambda, Run: runStore} }

// runStore records where the scores live: the score table and the snapshot the later blocks read. The rows equal the
// score rows; nothing is copied.
func runStore(ctx context.Context, b *runner.BlockInput) (runner.Output, error) {
	if err := ensureReady(ctx); err != nil {
		return runner.Output{}, err
	}
	data, err := mainData(b)
	if err != nil {
		return runner.Output{}, err
	}
	ref, _ := data["scores"].(map[string]any)
	table, _ := ref["table"].(string)
	key, _ := ref["snapshot"].(string)
	units, err := readUnits(ctx, data, "scores")
	if err != nil {
		return runner.Output{}, err
	}
	rows := 0
	for i := range units {
		rows += units[i].Rows
	}
	if want, ok := data["rows"].(float64); ok && int(want) != rows {
		return runner.Output{}, permanent("the score snapshot holds %d rows and the score block counted %d", rows, int(want))
	}
	if len(units) == 0 {
		return runner.Output{}, permanent("the score step handed on no scored %s, so there is nothing to store or pick from", mr.UnitPlural(b.Recipe.Unit.Kind))
	}
	n := int64(len(units))
	return runner.Output{Data: map[string]any{"scoreTable": table, "snapshot": key, "rows": rows, "units": len(units), "dataVersion": data["dataVersion"]},
		Counts: runner.Counts{In: n, Out: n}, Sentence: fmt.Sprintf("Stored %d scored %s from %s.", len(units), mr.UnitPlural(b.Recipe.Unit.Kind), table)}, nil
}
