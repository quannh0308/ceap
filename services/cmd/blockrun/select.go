package main

import (
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func selectHandler() runner.Handler { return runner.StubHandler(mr.BlockSelect) }
