package main

import (
	"context"
	"strings"
	"testing"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

func TestSwapServingLeavesEveryOtherBlockToSwapBlock(t *testing.T) {
	_, ok, err := swapServing(context.Background(), &runner.BlockInput{Block: mr.BlockTrain})
	if ok || err == nil || !strings.Contains(err.Error(), "runs CEAP's own code only") {
		t.Fatalf("the train block must reach swapBlock's refusal, got ok=%v err=%v", ok, err)
	}
}

const serveRecipe = `{"schema":1,"recipeId":"txn","title":"t","family":"fin","table":"fin","purpose":"classify","unit":{"kind":"account","key":["account_id"]},
"blocks":{"data":{"source":"default","version":1,"settings":{"key":["pk"],"time":"date"}},"features":{"source":"default","version":1,"settings":{"numbers":["amount"]}},
"target":{"source":"default","version":1,"settings":{"condition":"k = 'S'","label":"column","table":"fin","version":2}},
"select":{"source":"default","version":1,"settings":{"n":10,"rule":"top_n"}},"send":{"source":"default","version":1,"settings":{"kind":"list_only"}}}}`

func serveFixture(t *testing.T) (*runner.BlockInput, mr.Model) {
	t.Helper()
	r, err := mr.Parse([]byte(serveRecipe))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(envStage, "dev")
	t.Setenv(envImages, `{"huggingface-inference-cpu":"img@sha256:abc"}`)
	t.Setenv(envBucket, "bkt")
	old, oldCopy := describeTraining, servingCopy
	t.Cleanup(func() { describeTraining, servingCopy = old, oldCopy })
	servingCopy = func(context.Context, string, string) error { return nil }
	describeTraining = func(_ context.Context, name string) (trainingJobOf, error) {
		if name != "ceap-dev-r-1-xgboost-sagemaker" {
			t.Fatalf("read job %s", name)
		}
		j := trainingJobOf{HyperParameters: map[string]string{"out": "sagemaker/fin/r-1/candidates/xgboost-sagemaker", "model": "models/txn/0/xgboost-sagemaker"}, RoleArn: "arn:role"}
		j.ModelArtifacts.S3ModelArtifacts = "s3://b/model.tar.gz"
		return j, nil
	}
	in := &runner.BlockInput{Flow: mr.FlowInput{RecipeID: "txn", RunID: "r-9", ModelVersion: 1}, Recipe: r}
	m := mr.Model{Version: 1, Made: mr.Made{Backend: mr.BackendSageMaker, Learner: mr.LearnerXGBoost, JobArn: "arn:aws:sagemaker:r:a:training-job/ceap-dev-r-1-xgboost-sagemaker"}}
	return in, m
}

func TestAServeRequestReadsTheFilesOfTheVersionsOwnTrainingJob(t *testing.T) {
	in, m := serveFixture(t)
	req, err := buildServeRequest(context.Background(), in, m)
	if err != nil {
		t.Fatal(err)
	}
	if req.Trees != "sagemaker/fin/r-1/candidates/xgboost-sagemaker/model/trees.json" || req.Manifest != "sagemaker/fin/r-1/target/manifest.json" ||
		req.CalibratorKey != "sagemaker/fin/r-1/candidates/xgboost-sagemaker/model/calibrator.json" || req.ModelVersion != 1 || req.Compiled == nil {
		t.Fatalf("the trees come from the candidate's own folder, never models/<recipe>/<champion>/: %+v", req)
	}
	if serveUSD(mr.LearnerFinetune) <= serveUSD(mr.LearnerXGBoost) {
		t.Fatal("a network's transform hours are part of the serve job's largest cost")
	}
}

func TestANetworkServesFromItsServingCopyAndOtherLearnersAreRefused(t *testing.T) {
	in, m := serveFixture(t)
	m.Learner = mr.LearnerFinetune
	req, err := buildServeRequest(context.Background(), in, m)
	if err != nil || req.ModelData != "s3://bkt/sagemaker/fin/serving/txn/v1/model.tar.gz" || req.CPUImage != "img@sha256:abc" || req.Endpoint != "ceap-dev-txn" || req.Role != "arn:role" {
		t.Fatalf("%+v %v", req, err)
	}
	m.Learner = mr.LearnerEmbedKMeans
	if _, err := buildServeRequest(context.Background(), in, m); err == nil || !strings.Contains(err.Error(), "not served in batch yet") {
		t.Fatalf("got %v", err)
	}
}
