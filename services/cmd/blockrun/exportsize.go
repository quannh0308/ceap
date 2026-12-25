package main

import (
	"context"
	"math"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// The size rule of the window export a SageMaker candidate reads, a Glue run of the recipe job: on dev on 2026-12-25 one
// G.1X executor wrote about 20 + 2 x columns microseconds a row after a 2-minute start (tlc_slice 47,305,026 rows of 13
// columns in about 1,050 s, card_history 24,937,300 of 6 in about 780 s, fin_account 1,056,320 in about 165 s).
const (
	exportStartSeconds  = 120
	exportRowMicros     = 20
	exportColumnMicros  = 2
	exportTargetSeconds = 1080
	exportMaxExecutors  = 39
	exportTimeoutFactor = 3
	exportMinMinutes    = 30
	exportMaxMinutes    = 480
	exportWorkerType    = "G.1X"
	exportWorkerDPU     = 1
)

// ExportSize is the Glue run a window export gets: its workers, its time limit and its estimate.
type ExportSize struct {
	Workers, TimeoutMinutes, EstimateSeconds int
	USD                                      float64
}

// exportSizeOf sizes the window export from the rows and columns the run measured: enough executors that it should
// end in about 18 minutes, at most 39, and a time limit of three times its estimate, at least 30 minutes; an export
// that would not end inside 8 hours on 40 workers is refused before it starts, with its size and the limit.
func exportSizeOf(rows, values int64) (ExportSize, error) {
	cols := values / max(rows, 1)
	work := float64(rows) * float64(exportRowMicros+exportColumnMicros*cols) / 1e6
	executors := int(math.Min(exportMaxExecutors, math.Max(1, math.Ceil(work/exportTargetSeconds))))
	estimate := exportStartSeconds + int(math.Ceil(work/float64(executors)))
	minutes := int(math.Ceil(float64(exportTimeoutFactor*estimate) / 60))
	if minutes > exportMaxMinutes {
		return ExportSize{}, permanent("the window export of %s rows of %d columns needs about %d minutes on %d workers, and an export may run at most %d minutes on at most %d workers; narrow the recipe's rows or columns",
			thousands(float64(rows)), cols, estimate/60, exportMaxExecutors+1, exportMaxMinutes/exportTimeoutFactor, exportMaxExecutors+1)
	}
	workers := executors + 1
	minutes = max(minutes, exportMinMinutes)
	return ExportSize{Workers: workers, TimeoutMinutes: minutes, EstimateSeconds: estimate,
		USD: float64(workers*exportWorkerDPU) * float64(minutes) / 60 * glueDPUHour}, nil
}

// sizedExport is the run's export gate and its Glue size, from the same measured rows and columns as the training job.
func sizedExport(ctx context.Context, b *runner.BlockInput, gate *runner.Gate) (*runner.ExportSize, error) {
	rows, values, _ := trainSize(ctx, b)
	size, err := exportSizeOf(rows, values)
	if err != nil {
		return nil, err
	}
	gate.USD, gate.Minutes = size.USD, size.TimeoutMinutes
	return &runner.ExportSize{WorkerType: exportWorkerType, Workers: size.Workers, TimeoutMinutes: size.TimeoutMinutes}, nil
}
