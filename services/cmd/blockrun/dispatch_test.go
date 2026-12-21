package main

import (
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func TestEveryBlockHasAHandler(t *testing.T) {
	h := Handlers()
	for _, blocks := range mr.Flows {
		for _, b := range blocks {
			if h[b].Run == nil && h[b].Kind != runner.KindGlue {
				t.Errorf("block %s has no handler", b)
			}
		}
	}
	if h[mr.BlockArm].Kind != runner.KindArm {
		t.Fatal("the arm block must run under the arm role")
	}
}
