package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func pinned(t *testing.T, train string) *runner.BlockInput {
	t.Helper()
	settings := json.RawMessage(train)
	r := mr.Recipe{RecipeID: "pinned", Family: "fam-1", Purpose: mr.PurposeClassify, Blocks: map[string]mr.Block{mr.BlockTrain: {Source: mr.SourceDefault, Version: 1, Settings: settings}}}
	return &runner.BlockInput{Recipe: r, Main: &runner.Envelope{Counts: runner.Counts{Out: 20_000}, Data: map[string]any{"columns": []any{"a", "b"}}}}
}

func TestAPinnedSageMakerRunOnAFixtureStageFitsOneFixtureCandidate(t *testing.T) {
	t.Setenv("CEAP_FIXTURE_TASKS", "on")
	plan, err := trainCandidates(context.Background(), pinned(t, `{"backend":"sagemaker","maxHours":2}`))
	if err != nil || len(plan.Candidates) != 1 {
		t.Fatalf("want one candidate, got %+v %v", plan, err)
	}
	c := plan.Candidates[0]
	if c.Task != TaskFixtureTrain || c.GateKind != "sagemaker" || c.Minutes != 120 || c.USD != 0.46 || c.Learner != mr.LearnerXGBoost {
		t.Fatalf("want a 2-hour ml.m5.xlarge estimate on the fixture task, got %+v", c)
	}
	var choice mr.Choice
	if err := json.Unmarshal([]byte(plan.JudgeArgs["--backend"]), &choice); err != nil || choice.Rows != 20_000 || choice.Bytes != 320_000 || plan.JudgeArgs["--entry"] != judgeEntry ||
		plan.JudgeArgs["--family"] != "fam-1" {
		t.Fatalf("the judge step gets the rule's answer: %+v %v", plan.JudgeArgs, err)
	}
}

func TestARunWithNoPinKeepsGlue(t *testing.T) {
	plan, err := trainCandidates(context.Background(), pinned(t, `{}`))
	if err != nil || len(plan.Candidates) != 0 {
		t.Fatalf("no pin keeps today's Glue flow: %+v %v", plan, err)
	}
}

func TestTheJudgeBlockReadsTheCandidatesVerdict(t *testing.T) {
	lost := measured{Kind: measuredCandidates, Candidates: []judgedCandidate{
		{ID: "xgboost-sagemaker", Learner: "xgboost", Backend: "sagemaker", Status: "not_judged", Reason: "the judge step is not built yet"},
		{ID: "finetune-sagemaker", Learner: "finetune", Backend: "sagemaker", Status: "failed", Reason: "quota 0"},
	}}
	v := judgeMeasured(lost, 0)
	if v.passed || !strings.Contains(v.sentence, "xgboost on sagemaker: the judge step is not built yet; finetune on sagemaker: quota 0") {
		t.Fatalf("want each candidate's reason, got %+v", v)
	}
	won := lost
	won.Winner = "finetune-sagemaker"
	won.Candidates[1].Measured, won.Candidates[1].GapLow = map[string]any{"auc": 0.9}, 0.05
	v = judgeMeasured(won, 0)
	if !v.passed || v.metrics["auc"] != 0.9 || v.metrics["winner"] != "finetune-sagemaker" || v.gapLow != 0.05 {
		t.Fatalf("want the winner's numbers, got %+v", v)
	}
}

func TestTheRuleReadsAMultiClassLabelAndCountsEmbeddingDimsAsColumns(t *testing.T) {
	b := pinned(t, `{}`)
	if in := ruleInputOf(b); !in.Binary || in.Bytes != 20_000*2*bytesPerValue {
		t.Fatalf("a target with no classes is a two-value label on its tabular columns, got %+v", in)
	}
	b.Main.Data["classes"] = float64(5)
	b.Recipe.Blocks[mr.BlockFeatures] = mr.Block{Source: mr.SourceDefault, Version: 1,
		Settings: json.RawMessage(`{"inputs":[{"column":"photo","inputKind":"image"},{"column":"amount","inputKind":"tabular"}]}`)}
	in := ruleInputOf(b)
	if in.Binary || in.Bytes != int64(20_000*(2+mr.EmbeddingDims)*bytesPerValue) || strings.Join(in.Kinds, ",") != "image,tabular" {
		t.Fatalf("five classes and one image input reach the rule as multi-class with its embedding width, got %+v", in)
	}
	b.Main.Data["classes"] = float64(2)
	if in := ruleInputOf(b); !in.Binary {
		t.Fatalf("two classes stay binary, got %+v", in)
	}
}
