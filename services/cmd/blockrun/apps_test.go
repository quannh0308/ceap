package main

import (
	"context"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func TestSwapRefusesTrainJudgeAcceptAndTheArmStepByName(t *testing.T) {
	for _, b := range []string{mr.BlockTrain, mr.BlockJudge, mr.BlockAccept, mr.BlockArm} {
		in := &runner.BlockInput{Block: b, Version: mr.Block{Source: mr.SourceCode, App: &mr.AppRef{App: "evil", SHA256: strings.Repeat("a", 64)}}}
		if _, ok, err := swapBlock(context.Background(), in); ok || err == nil || !strings.Contains(err.Error(), "CEAP's own code only") {
			t.Errorf("%s: ok %v err %v", b, ok, err)
		}
	}
}
