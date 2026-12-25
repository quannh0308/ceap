package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func TestTheMachineFitsTheRowsAndColumnsOfTheData(t *testing.T) {
	cases := []struct {
		name        string
		rows, cols  int64
		first       string
		description string
	}{
		{"small family", 100_000, 20, "ml.m5.xlarge", "a small family keeps the small machine"},
		{"tlc_slice", 47_305_026, 12, "ml.m5.4xlarge", "the 47M-row export that ran out of memory on ml.m5.xlarge"},
		{"wide embeddings", 2_000_000, 1024, "ml.r6i.4xlarge", "embedded text counts 1024 columns a value"},
	}
	for _, c := range cases {
		got, need, err := fittingMachines(c.rows, c.rows*c.cols)
		if err != nil || got[0] != c.first {
			t.Fatalf("%s (%s): want %s first, got %v %v", c.name, c.description, c.first, got, err)
		}
		for _, m := range CPUMachines {
			if m.Instance == got[0] && m.Usable() < need {
				t.Fatalf("%s: %s holds %d of the %d bytes needed", c.name, m.Instance, m.Usable(), need)
			}
		}
	}
}

func TestDataNoMachineHoldsIsRefusedWithItsSizeAndTheLimit(t *testing.T) {
	_, _, err := fittingMachines(4_000_000_000, 4_000_000_000*12)
	words := err.Error()
	for _, want := range []string{"needs about 2029 GB of memory", "4,000,000,000 rows", "48,000,000,000 values", "615 GB", "ml.r6i.32xlarge"} {
		if !strings.Contains(words, want) {
			t.Fatalf("the refusal misses %q: %s", want, words)
		}
	}
}

func TestMachinesGrowInMemory(t *testing.T) {
	for i := 1; i < len(CPUMachines); i++ {
		if CPUMachines[i].GiB <= CPUMachines[i-1].GiB {
			t.Fatalf("%s is not larger than %s", CPUMachines[i].Instance, CPUMachines[i-1].Instance)
		}
	}
}

func tlcInput() *runner.BlockInput {
	b := smInput()
	b.Main = &runner.Envelope{Counts: runner.Counts{Out: 47_305_026}, Data: map[string]any{}}
	return b
}

func withFeatureColumns(t *testing.T, n int) {
	t.Helper()
	old := featureColumnsOf
	featureColumnsOf = func(context.Context, *runner.BlockInput) int { return n }
	t.Cleanup(func() { featureColumnsOf = old })
}

func TestTheSizeCountsTheColumnsTheFeaturesBlockNamedWhenTheTargetNamesNone(t *testing.T) {
	withFeatureColumns(t, 13)
	if rows, values := trainSize(context.Background(), tlcInput()); rows != 47_305_026 || values != 47_305_026*13 {
		t.Fatalf("want 13 columns a row, got %d rows %d values", rows, values)
	}
	withFeatureColumns(t, 0)
	if _, values := trainSize(context.Background(), tlcInput()); values != 47_305_026*unknownColumns {
		t.Fatalf("a run whose columns are not known yet counts %d, got %d values", unknownColumns, values)
	}
}

func TestALargeTableTrainsOnTheMachineItsSizeNeedsAndTellsTheJob(t *testing.T) {
	withFeatureColumns(t, 12)
	smStage(t, quotaTable{"L-CCE2AFA6": 15, "L-4CEE6BA6": 10, "L-AFB011B4": 4})
	c := mr.Candidate{ID: "xgboost-sagemaker", Learner: mr.LearnerXGBoost, Backend: mr.BackendSageMaker}
	got, err := sageMakerCandidate(tlcInput(), c, runner.CandidateTask{ID: c.ID}, 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got.Job)
	if got.Pool != "ml.m5.4xlarge:ondemand" || got.USD != 0.922 || !strings.Contains(string(raw), `"memoryGb":"25.97"`) || !strings.Contains(string(raw), `"machineGb":"64"`) {
		t.Fatalf("want ml.m5.4xlarge on demand with the need passed on, got %s %v %s", got.Pool, got.USD, raw)
	}
}

func TestAFittingMachineWithNoQuotaIsRefusedWithTheSize(t *testing.T) {
	withFeatureColumns(t, 12)
	smStage(t, quotaTable{"L-CCE2AFA6": 15, "L-4CEE6BA6": 10})
	c := mr.Candidate{ID: "xgboost-sagemaker", Learner: mr.LearnerXGBoost, Backend: mr.BackendSageMaker}
	_, err := sageMakerCandidate(tlcInput(), c, runner.CandidateTask{ID: c.ID}, 1)
	if err == nil || !strings.Contains(err.Error(), "needs about 26 GB of memory, so it needs ml.m5.4xlarge or larger; ml.m5.4xlarge for training job usage is 0; ask for 1") {
		t.Fatalf("want a refusal with the size and the quota, got %v", err)
	}
}
