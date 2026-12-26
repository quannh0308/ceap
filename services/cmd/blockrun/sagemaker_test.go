package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/servicequotas"
	sqtypes "github.com/aws/aws-sdk-go-v2/service/servicequotas/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
	"github.com/quannh0308/ceap/services/internal/models/smslot"
)

type quotaTable map[string]float64

func (q quotaTable) GetServiceQuota(_ context.Context, in *servicequotas.GetServiceQuotaInput, _ ...func(*servicequotas.Options)) (*servicequotas.GetServiceQuotaOutput, error) {
	return &servicequotas.GetServiceQuotaOutput{Quota: &sqtypes.ServiceQuota{Value: aws.Float64(q[aws.ToString(in.QuotaCode)])}}, nil
}

func (q quotaTable) ListServiceQuotas(context.Context, *servicequotas.ListServiceQuotasInput, ...func(*servicequotas.Options)) (*servicequotas.ListServiceQuotasOutput, error) {
	return &servicequotas.ListServiceQuotasOutput{}, nil
}

func smStage(t *testing.T, q quotaTable) *[]string {
	t.Helper()
	old := newModelOf
	newModelOf = func(context.Context, *runner.BlockInput) (int, error) { return 4, nil }
	t.Cleanup(func() { newModelOf = old })
	t.Setenv(envSubnets, "subnet-a,subnet-b")
	t.Setenv(envGroups, "sg-1")
	t.Setenv(envCode, "s3://assets/code.zip")
	t.Setenv(envCache, "s3://bucket/model-cache")
	t.Setenv(envBucket, "bucket")
	t.Setenv(envStage, "dev")
	t.Setenv(envImages, `{"sagemaker-xgboost-3":"x/xgb@sha256:aa","huggingface-training-gpu":"x/hf@sha256:bb"}`)
	asked := []string{}
	oldQ, oldR := quotaClient, roleOf
	quotaClient = func(context.Context) (smslot.Quotas, error) { return q, nil }
	roleOf = func(_ context.Context, family, recipe string) (string, error) {
		asked = append(asked, family+"/"+recipe)
		return "arn:aws:iam::1:role/ceap/dev/sm/ceap-dev-sm-" + family, nil
	}
	t.Cleanup(func() { quotaClient, roleOf = oldQ, oldR })
	return &asked
}

func smInput(kinds ...string) *runner.BlockInput {
	inputs := []map[string]string{}
	for _, k := range kinds {
		inputs = append(inputs, map[string]string{"column": "c_" + k, "inputKind": k})
	}
	features, _ := json.Marshal(map[string]any{"inputs": inputs})
	r := mr.Recipe{RecipeID: "rec", Family: "fam_a", Purpose: mr.PurposeClassify,
		Blocks: map[string]mr.Block{mr.BlockFeatures: {Settings: features}}}
	return &runner.BlockInput{Recipe: r, Flow: mr.FlowInput{RecipeID: "rec", RunID: "run-1", ModelVersion: 3},
		Main: &runner.Envelope{Counts: runner.Counts{Out: 6_000_000}, Data: map[string]any{"columns": []any{"a", "b"}, "positives": float64(600_000), "negatives": float64(5_400_000)}}}
}

func TestATreeCandidateRunsInThePrivateNetworkOnSpotWithItsFamilyRoleAndPinnedImage(t *testing.T) {
	asked := smStage(t, quotaTable{"L-CCE2AFA6": 15, "L-4CEE6BA6": 10})
	c := mr.Candidate{ID: "xgboost-sagemaker", Learner: mr.LearnerXGBoost, Backend: mr.BackendSageMaker}
	got, err := sageMakerCandidate(smInput(), c, runner.CandidateTask{ID: c.ID}, 1)
	if err != nil {
		t.Fatal(err)
	}
	if got.Task != TaskSageMakerTrain || got.Pool != "ml.m5.xlarge:spot" || got.USD != 0.23 || strings.Join(*asked, ",") != "fam_a/rec" {
		t.Fatalf("want a spot ml.m5.xlarge job of fam_a, got %+v %v", got, *asked)
	}
	raw, _ := json.Marshal(got.Job)
	for _, want := range []string{`"Subnets":["subnet-a","subnet-b"]`, `"EnableManagedSpotTraining":true`, `x/xgb@sha256:aa`,
		`s3://bucket/sagemaker/fam_a/run-1/target/window=train/`, `"MaxRuntimeInSeconds":7200`, `ceap_jobs.deep.xgb`,
		`sagemaker/fam_a/run-1/candidates/xgboost-sagemaker/checkpoints/`, `"model":"models/rec/4/xgboost-sagemaker"`} {
		if !strings.Contains(string(raw), want) {
			t.Fatalf("the job misses %s: %s", want, raw)
		}
	}
}

func TestAGPUQuotaOfZeroIsRefusedBeforeAnyRoleOrSpend(t *testing.T) {
	asked := smStage(t, quotaTable{})
	c := mr.Candidate{ID: "finetune-sagemaker", Learner: mr.LearnerFinetune, Backend: mr.BackendSageMaker}
	_, err := sageMakerCandidate(smInput(mr.InputText), c, runner.CandidateTask{}, 1)
	var p *runner.BlockPermanent
	if !errors.As(err, &p) || !strings.Contains(err.Error(), "ml.g5.xlarge for training job usage is 0; ask for 1") || len(*asked) != 0 {
		t.Fatalf("want a refusal before the role, got %v %v", err, *asked)
	}
}

func TestAFineTuneOfTextReadsItsBaseFromTheCacheAndAnImageFineTuneIsNotBuilt(t *testing.T) {
	smStage(t, quotaTable{"L-B6D80D9C": 1, "L-DE07CBDF": 1})
	c := mr.Candidate{ID: "finetune-sagemaker", Learner: mr.LearnerFinetune, Backend: mr.BackendSageMaker}
	got, err := sageMakerCandidate(smInput(mr.InputText), c, runner.CandidateTask{}, 1)
	if err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(got.Job)
	if !strings.Contains(string(raw), `s3://bucket/model-cache/distilroberta-base/`) || !strings.Contains(string(raw), `"VolumeSizeInGB":100`) {
		t.Fatalf("want the cached base: %s", raw)
	}
	if _, err := sageMakerCandidate(smInput(mr.InputImage), c, runner.CandidateTask{}, 1); err == nil || !strings.Contains(err.Error(), "not built yet") {
		t.Fatalf("want an image fine-tune refused, got %v", err)
	}
}

func TestAStageWithNoNetworkStartsNoJob(t *testing.T) {
	smStage(t, quotaTable{"L-CCE2AFA6": 15})
	t.Setenv(envSubnets, "")
	c := mr.Candidate{ID: "x", Learner: mr.LearnerXGBoost, Backend: mr.BackendSageMaker}
	if _, err := sageMakerCandidate(smInput(), c, runner.CandidateTask{}, 1); err == nil || !strings.Contains(err.Error(), "network is not set up") {
		t.Fatalf("want a refusal, got %v", err)
	}
}

func TestJobNamesFitSageMaker(t *testing.T) {
	n := JobName("dev", strings.Repeat("r", 80), "finetune-sagemaker")
	if len(n) > 63 || strings.HasSuffix(n, "-") || !strings.HasPrefix(n, "ceap-dev-") {
		t.Fatalf("bad name %s", n)
	}
	gate, args := exportPlan(smInput(mr.InputText))
	if gate.USD <= 0 || args["--entry"] != "export" || !strings.Contains(args["--inputs"], `"inputKind":"text"`) || args["--family"] != "fam_a" {
		t.Fatalf("bad export plan %+v %+v", gate, args)
	}
	if _, args := exportPlan(&runner.BlockInput{Recipe: mr.Recipe{Family: "f"}, Flow: mr.FlowInput{RunID: "r"}}); args["--inputs"] != "[]" {
		t.Fatalf("a recipe with no declared inputs exports none, got %s", args["--inputs"])
	}
}

func TestTwoVersionsTrainedUnderOneChampionKeepTheirOwnModelFiles(t *testing.T) {
	smStage(t, quotaTable{"L-CCE2AFA6": 15, "L-4CEE6BA6": 10})
	c := mr.Candidate{ID: "xgboost-sagemaker", Learner: mr.LearnerXGBoost, Backend: mr.BackendSageMaker}
	keys := map[string]bool{}
	for _, version := range []int{4, 5} {
		newModelOf = func(context.Context, *runner.BlockInput) (int, error) { return version, nil }
		in := smInput()
		in.Flow.RunID = fmt.Sprintf("run-%d", version)
		got, err := sageMakerCandidate(in, c, runner.CandidateTask{ID: c.ID}, 1)
		if err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(got.Job)
		want := fmt.Sprintf(`"model":"models/rec/%d/xgboost-sagemaker"`, version)
		if in.Flow.ModelVersion != 3 || !strings.Contains(string(raw), want) {
			t.Fatalf("a version trained under champion 3 writes under its own number %d: %s", version, raw)
		}
		keys[want] = true
	}
	if len(keys) != 2 {
		t.Fatalf("two versions share one model folder: %v", keys)
	}
}
