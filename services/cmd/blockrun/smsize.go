package main

import (
	"fmt"
	"math"
)

// The memory rule of a CPU SageMaker training job: the job holds each window in memory as a frame, a float32 matrix
// and the learner's own matrix, so its peak grows with the values it reads. jobs/src/ceap_jobs/deep/size.py holds
// the same numbers and checks the export it actually reads.
const (
	trainValueBytes  = 32
	trainRowBytes    = 160
	trainFixedBytes  = 2 << 30
	trainUsableShare = 0.8
	gib              = 1 << 30
)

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

// TrainMemory is the memory a CPU training job needs for rows and values (rows times columns) read from the data.
func TrainMemory(rows, values int64) int64 {
	return rows*trainRowBytes + values*trainValueBytes + trainFixedBytes
}

// Usable is how much of a machine's memory a training job may count on.
func (m MachineSize) Usable() int64 { return int64(float64(m.GiB) * gib * trainUsableShare) }

// fittingMachines are the CPU machines whose usable memory holds the need, smallest first, or a refusal that names
// the size and the largest machine when none does.
func fittingMachines(rows, values int64) (instances []string, need int64, err error) {
	need = TrainMemory(rows, values)
	for _, m := range CPUMachines {
		if m.Usable() >= need {
			instances = append(instances, m.Instance)
		}
	}
	if len(instances) == 0 {
		top := CPUMachines[len(CPUMachines)-1]
		return nil, need, permanent("the training data needs about %s of memory (%s rows, %s values), more than the %s CEAP may count on of %s, the largest machine it may use; narrow the recipe's rows or columns",
			gbWords(need), thousands(float64(rows)), thousands(float64(values)), gbWords(top.Usable()), top.Instance)
	}
	return instances, need, nil
}

func gbWords(b int64) string { return fmt.Sprintf("%d GB", int64(math.Ceil(float64(b)/gib))) }
