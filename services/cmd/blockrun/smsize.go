package main

import (
	"context"
	"fmt"
	"math"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// The memory rule of a CPU SageMaker training job: the job holds each window in memory as a frame, a float32 matrix
// and the learner's own matrix, so its peak grows with the values it reads, and a multi-class learner keeps a gradient,
// a prediction and a score per class per row. jobs/src/ceap_jobs/deep/size.py holds the same numbers (a test keeps
// them equal) and checks the export it actually reads.
const (
	trainValueBytes  = 32
	trainRowBytes    = 160
	trainClassBytes  = 32
	binaryClasses    = 2
	exportMaxClasses = 50
	trainFixedBytes  = 2 << 30
	trainUsableShare = 0.6
	unknownColumns   = 32
	gib              = 1 << 30
)

// memorySize is what the planner measured of a CPU training job: the memory it needs and the label's class count.
type memorySize struct {
	Need, Classes int64
}

// MachineSize is one CPU training instance type and its memory.
type MachineSize struct {
	Instance string
	GiB      int
}

// CPUMachines are the CPU training machines CEAP may pick, smallest memory first.
var CPUMachines = []MachineSize{
	{"ml.m5.xlarge", 16}, {"ml.m5.2xlarge", 32}, {"ml.m5.4xlarge", 64}, {"ml.r6i.4xlarge", 128},
	{"ml.r6i.8xlarge", 256}, {"ml.r6i.16xlarge", 512}, {"ml.r6i.24xlarge", 768}, {"ml.r6i.32xlarge", 1024},
}

// TrainMemory is the memory a CPU training job needs for rows, values (rows times columns) and the label's classes.
// A run with no label (classes 0, a segment or forecast run) has no class term.
func TrainMemory(rows, values, classes int64) int64 {
	return rows*(trainRowBytes+classTerm(classes)) + values*trainValueBytes + trainFixedBytes
}

func classTerm(classes int64) int64 {
	if classes == 0 {
		return 0
	}
	return max(classes, binaryClasses) * trainClassBytes
}

func classWords(classes int64) string {
	if classes == 0 {
		return "no label"
	}
	return fmt.Sprintf("%d classes", max(classes, binaryClasses))
}

// Usable is how much of a machine's listed memory a training job may count on: the job sees about 77% of it (12.37 GB
// of ml.m5.xlarge's 16, measured on dev on 2026-12-25), and the job's own check counts on 80% of what it sees.
func (m MachineSize) Usable() int64 { return int64(float64(m.GiB) * gib * trainUsableShare) }

// fittingMachines are the CPU machines whose usable memory holds the need, smallest first, or a refusal that names
// the size and the largest machine when none does.
func fittingMachines(rows, values, classes int64) (instances []string, need int64, err error) {
	need = TrainMemory(rows, values, classes)
	for _, m := range CPUMachines {
		if m.Usable() >= need {
			instances = append(instances, m.Instance)
		}
	}
	if len(instances) == 0 {
		top := CPUMachines[len(CPUMachines)-1]
		return nil, need, permanent("the training data needs about %s of memory (%s rows, %s values, %s), more than the %s CEAP may count on of %s, the largest machine it may use; narrow the recipe's rows or columns",
			gbWords(need), thousands(float64(rows)), thousands(float64(values)), classWords(classes), gbWords(top.Usable()), top.Instance)
	}
	return instances, need, nil
}

func gbWords(b int64) string { return fmt.Sprintf("%d GB", int64(math.Ceil(float64(b)/gib))) }

// featureColumnsOf is how many columns the run's features block named, 0 when it named none.
var featureColumnsOf = func(ctx context.Context, b *runner.BlockInput) int {
	if _, ok := b.Carry[mr.BlockFeatures]; !ok {
		return 0
	}
	env, err := blockDeps().carried(ctx, b, mr.BlockFeatures)
	if err != nil {
		return 0
	}
	cols, _ := env.Data["columns"].([]any)
	return len(cols)
}

// trainSize is the rows, values and classes a training job reads: the target's rows times the larger of the columns
// the target and the features block measured, each embedded input counted at its width, and the label's classes the
// target counted. A train step that builds its own features names none, so it counts as unknownColumns until the job
// checks the export itself.
func trainSize(ctx context.Context, b *runner.BlockInput) (rows, values, classes int64) {
	if b.Main == nil {
		return 0, 0, binaryClasses
	}
	if labelled(b.Recipe.Purpose) {
		classes, _ = labelClassesOf(b.Main.Data)
	} else {
		classes = 0
	}
	cols, _ := b.Main.Data["columns"].([]any)
	n := max(len(cols), featureColumnsOf(ctx, b))
	if n == 0 {
		n = unknownColumns
	}
	for _, f := range b.Recipe.Features() {
		if f.InputKind != mr.InputTabular {
			n += mr.EmbeddingDims
		}
	}
	return b.Main.Counts.Out, b.Main.Counts.Out * int64(n), classes
}

// labelClassesOf is how many values the target's label has, from the target's own output: its class count when it
// writes one, two when it counted positives and negatives (the column and event targets do,
// jobs/src/ceap_jobs/blocks/train.py and event.py), and otherwise the export's limit of 50, so a label of unknown
// width is never sized as a small one. known says the count came from the target.
func labelClassesOf(data map[string]any) (classes int64, known bool) {
	switch n := data["classes"].(type) {
	case float64:
		if n >= binaryClasses {
			return int64(n), true
		}
	case []any:
		if len(n) >= binaryClasses {
			return int64(len(n)), true
		}
	}
	_, pos := data["positives"].(float64)
	_, neg := data["negatives"].(float64)
	if pos && neg {
		return binaryClasses, true
	}
	return exportMaxClasses, false
}

// labelled says whether a purpose learns a label; a segment, forecast, anomaly or changes run has none.
func labelled(purpose string) bool {
	return purpose == mr.PurposeClassify || purpose == mr.PurposeRank
}

func machineGiB(instance string) int {
	for _, m := range CPUMachines {
		if m.Instance == instance {
			return m.GiB
		}
	}
	return 0
}
