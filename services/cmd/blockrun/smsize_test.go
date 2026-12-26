package main

import (
	"context"
	"encoding/json"
	"os"
	"regexp"
	"strconv"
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
		got, need, err := fittingMachines(c.rows, c.rows*c.cols, 2)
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
	_, _, err := fittingMachines(4_000_000_000, 4_000_000_000*12, 2)
	words := err.Error()
	for _, want := range []string{"needs about 2267 GB of memory", "4,000,000,000 rows", "48,000,000,000 values", "615 GB", "ml.r6i.32xlarge"} {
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
	b.Main = &runner.Envelope{Counts: runner.Counts{Out: 47_305_026}, Data: map[string]any{"positives": float64(30_967_082), "negatives": float64(16_337_944)}}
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
	if rows, values, classes := trainSize(context.Background(), tlcInput()); rows != 47_305_026 || values != 47_305_026*13 || classes != 2 {
		t.Fatalf("want 13 columns a row, got %d rows %d values", rows, values)
	}
	withFeatureColumns(t, 0)
	if _, values, _ := trainSize(context.Background(), tlcInput()); values != 47_305_026*unknownColumns {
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
	if got.Pool != "ml.m5.4xlarge:ondemand" || got.USD != 0.922 || !strings.Contains(string(raw), `"memoryGb":"28.79"`) || !strings.Contains(string(raw), `"machineGb":"64"`) {
		t.Fatalf("want ml.m5.4xlarge on demand with the need passed on, got %s %v %s", got.Pool, got.USD, raw)
	}
}

func TestAFittingMachineWithNoQuotaIsRefusedWithTheSize(t *testing.T) {
	withFeatureColumns(t, 12)
	smStage(t, quotaTable{"L-CCE2AFA6": 15, "L-4CEE6BA6": 10})
	c := mr.Candidate{ID: "xgboost-sagemaker", Learner: mr.LearnerXGBoost, Backend: mr.BackendSageMaker}
	_, err := sageMakerCandidate(tlcInput(), c, runner.CandidateTask{ID: c.ID}, 1)
	if err == nil || !strings.Contains(err.Error(), "needs about 29 GB of memory, so it needs ml.m5.4xlarge or larger; ml.m5.4xlarge for training job usage is 0; ask for 1") {
		t.Fatalf("want a refusal with the size and the quota, got %v", err)
	}
}

func TestTheJobCountsTheSameMemoryRuleAsThePlanner(t *testing.T) {
	raw, err := os.ReadFile("../../../jobs/src/ceap_jobs/deep/size.py")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]int64{"VALUE_BYTES": trainValueBytes, "ROW_BYTES": trainRowBytes, "CLASS_BYTES": trainClassBytes, "BINARY": binaryClasses}
	for name, v := range want {
		m := regexp.MustCompile(`(?m)^` + name + ` = (\d+)$`).FindSubmatch(raw)
		if m == nil {
			t.Fatalf("size.py names no %s", name)
		}
		if got, _ := strconv.ParseInt(string(m[1]), 10, 64); got != v {
			t.Fatalf("size.py %s is %d, the planner uses %d", name, got, v)
		}
	}
	if !regexp.MustCompile(`(?m)^FIXED_BYTES = 2 << 30$`).Match(raw) || trainFixedBytes != 2<<30 {
		t.Fatal("the fixed part differs between size.py and the planner")
	}
}

func TestAManyClassLabelGetsALargerMachine(t *testing.T) {
	two, _, _ := fittingMachines(20_000_000, 20_000_000*6, 2)
	fifty, need, _ := fittingMachines(20_000_000, 20_000_000*6, 50)
	if two[0] == fifty[0] || need < 20_000_000*50*trainClassBytes {
		t.Fatalf("a 50-class label should need more than a 2-class one: %v vs %v (%d)", two, fifty, need)
	}
}

func TestTheClassCountComesFromTheTarget(t *testing.T) {
	withFeatureColumns(t, 6)
	b := tlcInput()
	b.Main.Data["classes"] = float64(50)
	if _, _, classes := trainSize(context.Background(), b); classes != 50 {
		t.Fatalf("want 50 classes, got %d", classes)
	}
}

func TestThePlannerReadsTheLabelsClassCountFromTheTargetsOwnOutput(t *testing.T) {
	withFeatureColumns(t, 13)
	b := tlcInput()
	if _, _, classes := trainSize(context.Background(), b); classes != 2 {
		t.Fatalf("a target that counted positives and negatives has a two-value label, got %d", classes)
	}
	delete(b.Main.Data, "positives")
	if _, _, classes := trainSize(context.Background(), b); classes != exportMaxClasses {
		t.Fatalf("a target that counts no classes is sized at the export's limit of %d, got %d", exportMaxClasses, classes)
	}
	b.Main.Data["classes"] = []any{"a", "b", "c", "d", "e", "f", "g"}
	if _, _, classes := trainSize(context.Background(), b); classes != 7 {
		t.Fatalf("a target that lists its classes is sized by them, got %d", classes)
	}
}

// TestTheTargetsWriteTheCountsThePlannerReads fails when a target step stops writing the positives and negatives the
// planner counts the label's classes from.
func TestTheTargetsWriteTheCountsThePlannerReads(t *testing.T) {
	for _, f := range []string{"train.py", "event.py"} {
		raw, err := os.ReadFile("../../../jobs/src/ceap_jobs/blocks/" + f)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{`"positives": pos,`, `"negatives": neg,`} {
			if !strings.Contains(string(raw), key) {
				t.Fatalf("%s no longer writes %s into its target output, which the planner reads", f, key)
			}
		}
	}
	raw, err := os.ReadFile("../../../jobs/src/ceap_jobs/deep/export.py")
	if err != nil || !regexp.MustCompile(`(?m)^MAX_CLASSES = 50$`).Match(raw) {
		t.Fatalf("deep/export.py MAX_CLASSES differs from the planner's %d: %v", exportMaxClasses, err)
	}
}

func TestASageMakerRunPlansItsExportAtItsSize(t *testing.T) {
	smStage(t, quotaTable{"L-CCE2AFA6": 15, "L-4CEE6BA6": 10, "L-AFB011B4": 4})
	withFeatureColumns(t, 13)
	b := tlcInput()
	b.Recipe.Blocks[mr.BlockTrain] = mr.Block{Source: mr.SourceDefault, Version: 1, Settings: json.RawMessage(`{"backend":"sagemaker","learner":"xgboost"}`)}
	plan, err := trainCandidates(context.Background(), b)
	if err != nil || plan.Export == nil || plan.ExportSize == nil {
		t.Fatalf("want a sized export on the plan, got %+v %v", plan, err)
	}
	if plan.ExportSize.Workers != 4 || plan.ExportSize.TimeoutMinutes != 43 || plan.ExportSize.WorkerType != "G.1X" || plan.Export.Minutes != 43 {
		t.Fatalf("want 4 G.1X workers and 43 minutes for 47,305,026 rows of 13 columns, got %+v %+v", plan.ExportSize, plan.Export)
	}
	raw, _ := json.Marshal(plan.Candidates[0].Job)
	if !strings.Contains(string(raw), `"classes":"2"`) {
		t.Fatalf("the job is told the planner's class count: %s", raw)
	}
}

func TestARunWithNoLabelHasNoClassTermAndTellsTheJobNone(t *testing.T) {
	withFeatureColumns(t, 13)
	b := tlcInput()
	delete(b.Main.Data, "positives")
	delete(b.Main.Data, "negatives")
	for _, p := range []string{mr.PurposeSegment, mr.PurposeForecast} {
		b.Recipe.Purpose = p
		rows, values, classes := trainSize(context.Background(), b)
		if classes != 0 || TrainMemory(rows, values, classes) != rows*trainRowBytes+values*trainValueBytes+trainFixedBytes {
			t.Fatalf("a %s run has no label, so no class term: classes %d", p, classes)
		}
	}
	smStage(t, quotaTable{"L-CCE2AFA6": 15, "L-4CEE6BA6": 10, "L-AFB011B4": 4})
	b.Recipe.Purpose = mr.PurposeSegment
	c := mr.Candidate{ID: "kmeans-sagemaker", Learner: mr.LearnerEmbedKMeans, Backend: mr.BackendSageMaker}
	got, err := sageMakerCandidate(b, c, runner.CandidateTask{ID: c.ID}, 1)
	raw, _ := json.Marshal(got.Job)
	if err != nil || strings.Contains(string(raw), `"classes"`) || !strings.Contains(string(raw), `"memoryGb":"27.38"`) {
		t.Fatalf("a segment job gets no class count and is sized without one: %v %s", err, raw)
	}
}

func TestALabelledRunWithAnUnknownClassCountKeepsTheLargerEstimate(t *testing.T) {
	withFeatureColumns(t, 13)
	b := tlcInput()
	delete(b.Main.Data, "positives")
	for _, p := range []string{mr.PurposeClassify, mr.PurposeRank} {
		b.Recipe.Purpose = p
		if _, _, classes := trainSize(context.Background(), b); classes != exportMaxClasses {
			t.Fatalf("a %s run whose target counted no classes is sized at %d, got %d", p, exportMaxClasses, classes)
		}
	}
}
