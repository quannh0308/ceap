package modelrecipe

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/plain"
)

func TestABlockKeepsTheLogPageOfEachCandidateThatNamesOne(t *testing.T) {
	data := map[string]any{"candidates": []any{
		map[string]any{"learner": "xgboost", "backend": "sagemaker", "logUrl": "https://us-east-1.console.aws.amazon.com/cloudwatch/home"},
		map[string]any{"learner": "xgboost", "backend": "glue"},
		map[string]any{"learner": "app", "backend": "sagemaker", "logUrl": "javascript:alert(1)"},
	}}
	got := LogsOf(data)
	if len(got) != 1 || got[0].Label != "Logs of the xgboost job on sagemaker" {
		t.Fatalf("want one link for the job that named an https page, got %+v", got)
	}
}

func TestATrainBlockKeepsTheBackendsAndJobsItsCandidatesRanOn(t *testing.T) {
	data := map[string]any{"candidates": []any{
		map[string]any{"id": "xgboost-sagemaker", "backend": "sagemaker", "status": "failed", "jobArn": "arn:aws:sagemaker:us-east-1:1:training-job/ceap-dev-r-1-xgboost-sagemaker"},
		map[string]any{"id": "app", "backend": "sagemaker", "status": "failed", "jobArn": "arn:aws:sagemaker:us-east-1:1:training-job/ceap-dev-app-9"},
		map[string]any{"id": "refused", "backend": "sagemaker", "status": "refused"},
	}}
	backends, jobs := CandidatesRan(data)
	if len(backends) != 1 || backends[0] != BackendSageMaker || len(jobs) != 2 || jobs[0] != "ceap-dev-r-1-xgboost-sagemaker" || jobs[1] != "ceap-dev-app-9" {
		t.Fatalf("backends %v jobs %v", backends, jobs)
	}
	if b, j := CandidatesRan(map[string]any{}); b != nil || j != nil {
		t.Fatalf("a block with no candidates names none: %v %v", b, j)
	}
}

func TestTheOutOfMemoryWordsReadAsWrittenThroughTheReadRule(t *testing.T) {
	words := "No candidate of 1 passed. xgboost on sagemaker: the machine was too small: the SageMaker training job ceap-dev-r-01MAQ0RK4QNNQAJ63XX5PDQ5G4-xgboost-sagemaker ran on ml.m5.xlarge, which has 16 GB, and CEAP had estimated it needs about 10.5 GB, but the data it read needed more memory than that machine has."
	if got := plain.Text(words); got != words {
		t.Fatalf("the read rule changed the words:\n%s", got)
	}
}
