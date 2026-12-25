// Package gates is the one source of the counts a train step needs, shared by the Go checks and the Python jobs.
package gates

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"math"
)

//go:embed train.json
var trainFile []byte

// TrainGates are the counts a classify train step needs in its windows.
type TrainGates struct {
	WindowCuts        [2]float64 `json:"windowCuts"`
	MinTrainPositives int64      `json:"minTrainPositives"`
	MinTrainNegatives int64      `json:"minTrainNegatives"`
	MinTestPositives  int64      `json:"minTestPositives"`
}

// Train is the train gates the Python train step applies.
var Train = mustRead()

func mustRead() TrainGates {
	var g TrainGates
	if err := json.Unmarshal(trainFile, &g); err != nil {
		panic(fmt.Sprintf("read the train gates: %v", err))
	}
	return g
}

// TrainShare is the share of rows the train window holds.
func (g TrainGates) TrainShare() float64 { return g.WindowCuts[0] }

// TestShare is the share of rows the test window holds.
func (g TrainGates) TestShare() float64 { return 1 - g.WindowCuts[1] }

// Refusal is why the train step would refuse a label with these counts when its rows spread over time as the windows
// cut them, or "" when each window is expected to hold what the step needs.
func (g TrainGates) Refusal(positives, negatives int64) string {
	trainPos, trainNeg := float64(positives)*g.TrainShare(), float64(negatives)*g.TrainShare()
	testPos := float64(positives) * g.TestShare()
	switch {
	case trainPos < float64(g.MinTrainPositives) || trainNeg < float64(g.MinTrainNegatives):
		return fmt.Sprintf("its train window would hold about %s positives and %s negatives, and training needs %s of each",
			Count(int64(trainPos)), Count(int64(trainNeg)), Count(g.MinTrainPositives))
	case testPos < float64(g.MinTestPositives):
		return fmt.Sprintf("its test window would hold about %s positives, and training needs %s", Count(int64(testPos)), Count(g.MinTestPositives))
	}
	return ""
}

// MinPositives is the fewest positives a label needs for its train and test windows to reach the gates.
func (g TrainGates) MinPositives() int64 {
	return int64(math.Ceil(max(float64(g.MinTrainPositives)/g.TrainShare(), float64(g.MinTestPositives)/g.TestShare())))
}

// Count writes a whole number with thousands commas.
func Count(n int64) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0 && s[i-1] != '-'; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}
