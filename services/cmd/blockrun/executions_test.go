package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/recipetest"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

type fakeDescriber map[string]sfntypes.ExecutionStatus

func (f fakeDescriber) DescribeExecution(_ context.Context, in *sfn.DescribeExecutionInput, _ ...func(*sfn.Options)) (*sfn.DescribeExecutionOutput, error) {
	arn := aws.ToString(in.ExecutionArn)
	if strings.HasSuffix(arn, ":denied") {
		return nil, errors.New("AccessDenied")
	}
	st, ok := f[arn]
	if !ok {
		return nil, &sfntypes.ExecutionDoesNotExist{}
	}
	return &sfn.DescribeExecutionOutput{Status: st}, nil
}

func TestAnExecutionIsRunningOnlyWhileStepFunctionsSaysSo(t *testing.T) {
	p := "arn:aws:states:r:1:execution:ceap-dev-recipe-"
	e := recipeExecutions{prefix: p, api: fakeDescriber{
		p + "train:r-live": sfntypes.ExecutionStatusRunning, p + "train:r-aborted": sfntypes.ExecutionStatusAborted,
		p + "score:r-timed": sfntypes.ExecutionStatusTimedOut, p + "experiment:r-old": sfntypes.ExecutionStatusRunning,
	}}
	ctx := context.Background()
	for _, c := range []struct {
		flow, exec string
		want       bool
	}{{"train", "r-live", true}, {"train", "r-aborted", false}, {"score", "r-timed", false}, {"train", "r-gone", false}, {"", "r-old", true}, {"", "r-gone", false}} {
		if got, err := e.Running(ctx, c.flow, c.exec); err != nil || got != c.want {
			t.Errorf("%s %s: %v %v, want %v", c.flow, c.exec, got, err, c.want)
		}
	}
	if _, err := e.Running(ctx, "train", "denied"); err == nil {
		t.Fatal("a read that failed must not count as stopped")
	}
}

type stoppedRuns map[string]bool

func (s stoppedRuns) Running(_ context.Context, _, run string) (bool, error) {
	if run == "r-unreadable" {
		return false, errors.New("throttled")
	}
	return !s[run], nil
}

func (stoppedRuns) Input(context.Context, string) (mr.FlowInput, error) { return mr.FlowInput{}, nil }

func TestAFullPoolFreesAtOnceTheLeasesOfRunsThatNoLongerRun(t *testing.T) {
	st := mr.NewStore(recipetest.NewDB(), &recipetest.S3{}, "state", "artifacts")
	ctx := context.Background()
	pool := "ml.m5.xlarge:spot"
	for n, holder := range []string{"r-live/app", "r-aborted/xgboost-sagemaker"} {
		if err := st.TakeSageMakerSlot(ctx, mr.SageMakerSlot{Pool: pool, N: n + 1, Holder: holder, Until: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	defer func(old runner.Executions) { flowRunning = old }(flowRunning)
	flowRunning = stoppedRuns{"r-aborted": true}
	if err := reclaimLeases(ctx, st, pool); err != nil {
		t.Fatal(err)
	}
	left, _ := st.SageMakerSlots(ctx, pool)
	if len(left) != 1 || left[0].Holder != "r-live/app" {
		t.Fatalf("only the stopped run's lease is freed: %+v", left)
	}
	if err := st.TakeSageMakerSlot(ctx, mr.SageMakerSlot{Pool: pool, N: 2, Holder: "r-unreadable/app", Until: time.Now().Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if err := reclaimLeases(ctx, st, pool); err == nil {
		t.Fatal("a holder that cannot be read must stop the reclaim, not be freed")
	}
	if left, _ := st.SageMakerSlots(ctx, pool); len(left) != 2 {
		t.Fatalf("%+v", left)
	}
}
