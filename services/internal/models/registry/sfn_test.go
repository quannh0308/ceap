package registry

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/sfn/types"
)

type fakeSFN struct {
	running  []string
	listErr  error
	startErr error
	started  *sfn.StartExecutionInput
}

func (f *fakeSFN) ListExecutions(context.Context, *sfn.ListExecutionsInput, ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error) {
	out := &sfn.ListExecutionsOutput{}
	for _, n := range f.running {
		out.Executions = append(out.Executions, types.ExecutionListItem{Name: aws.String(n)})
	}
	return out, f.listErr
}

func (f *fakeSFN) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	f.started = in
	return &sfn.StartExecutionOutput{ExecutionArn: aws.String("arn:exec:" + *in.Name)}, f.startErr
}

func TestStartTraining(t *testing.T) {
	cases := []struct {
		name    string
		fake    *fakeSFN
		wantErr bool
		want    error
	}{
		{"starts", &fakeSFN{running: []string{"other-model-1"}}, false, nil},
		{"busy", &fakeSFN{running: []string{"response-propensity-01J"}}, true, ErrTrainingInProgress},
		{"list fails", &fakeSFN{listErr: errors.New("boom")}, true, nil},
		{"start fails", &fakeSFN{startErr: errors.New("boom")}, true, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := NewStepFunctionsTrainer(tc.fake, "arn:train").StartTraining(context.Background(), "response-propensity", Target{Program: "review-request", Dataset: "olist", Unit: "u_orders"})
			if (err != nil) != tc.wantErr || (tc.want != nil && !errors.Is(err, tc.want)) {
				t.Fatalf("err = %v", err)
			}
			if !tc.wantErr && (!strings.HasPrefix(id, "arn:exec:response-propensity-") || *tc.fake.started.Input != `{"dataset":"olist","model":"response-propensity","program":"review-request","unit":"u_orders"}`) {
				t.Fatalf("id %q input %v", id, tc.fake.started)
			}
		})
	}
}
