package main

import (
	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func Handlers() map[string]runner.Handler {
	h := runner.StubHandlers()
	h[mr.BlockFilter] = filterHandler()
	h[mr.BlockSelect] = selectHandler()
	h[mr.BlockArm] = armHandler()
	h[mr.BlockSend] = sendHandler()
	h[mr.BlockData] = dataHandler()
	h[mr.BlockFeatures] = featuresHandler()
	h[mr.BlockTarget] = targetHandler()
	h[mr.BlockTrain] = trainHandler()
	h[mr.BlockJudge] = judgeHandler()
	h[mr.BlockAccept] = acceptHandler()
	h[mr.BlockScore] = scoreHandler()
	h[mr.BlockStore] = storeHandler()
	h[mr.BlockMonitor] = monitorHandler()
	h[mr.BlockMeasure] = measureHandler()
	h[mr.BlockSetup] = setupHandler()
	h[mr.BlockTrial] = trialHandler()
	h[mr.BlockCompare] = compareHandler()
	h[mr.BlockPromote] = promoteHandler()
	return h
}
