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

func TestTheOutOfMemoryWordsReadAsWrittenThroughTheReadRule(t *testing.T) {
	words := "No candidate of 1 passed. xgboost on sagemaker: the machine was too small: the SageMaker training job ceap-dev-r-01MAQ0RK4QNNQAJ63XX5PDQ5G4-xgboost-sagemaker ran on ml.m5.xlarge, which has 16 GB, and CEAP had estimated it needs about 10.5 GB, but the data it read needed more memory than that machine has."
	if got := plain.Text(words); got != words {
		t.Fatalf("the read rule changed the words:\n%s", got)
	}
}
