package main

import (
	"context"
	"slices"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// ownBlocks run CEAP's code whatever a recipe or an app says: Swap refuses them by name before it looks up an app.
var ownBlocks = []string{mr.BlockTrain, mr.BlockJudge, mr.BlockAccept, mr.BlockArm}

// swapBlock gives the handler of a block an app fills; every other block keeps its own handler.
func swapBlock(_ context.Context, in *runner.BlockInput) (runner.Handler, bool, error) {
	if slices.Contains(ownBlocks, in.Block) || slices.Contains(runner.Protected, in.Block) {
		return runner.Handler{}, false, permanent("the %s block runs CEAP's own code only; no app can fill it", in.Block)
	}
	return runner.Handler{}, false, nil
}
