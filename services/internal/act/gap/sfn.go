package gap

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/oklog/ulid/v2"

	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

type StepFunctionsAPI interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

type StepFunctionsStarter struct {
	client  StepFunctionsAPI
	machine string
}

func NewStepFunctionsStarter(client StepFunctionsAPI, machine string) *StepFunctionsStarter {
	return &StepFunctionsStarter{client: client, machine: machine}
}

func (s *StepFunctionsStarter) StartRun(ctx context.Context, in RunInput) error {
	body, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("encode run %s: %w", in.RunID, err)
	}
	start := &sfn.StartExecutionInput{StateMachineArn: aws.String(s.machine), Name: aws.String(in.RunID), Input: aws.String(string(body))}
	if header := obs.LambdaHeader(ctx); header != "" {
		start.TraceHeader = aws.String(header)
	}
	_, err = s.client.StartExecution(ctx, start)
	if err != nil {
		return fmt.Errorf("start execution %s: %w", in.RunID, err)
	}
	return nil
}

func NewRunID() string { return ulid.Make().String() }
