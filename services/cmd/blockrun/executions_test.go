package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"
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
