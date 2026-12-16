package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/sfn/types"
	"github.com/oklog/ulid/v2"
)

type StepFunctionsAPI interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
	ListExecutions(ctx context.Context, in *sfn.ListExecutionsInput, opts ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error)
}

type StepFunctionsTrainer struct {
	client  StepFunctionsAPI
	machine string
}

func NewStepFunctionsTrainer(client StepFunctionsAPI, machine string) *StepFunctionsTrainer {
	return &StepFunctionsTrainer{client: client, machine: machine}
}

func (s *StepFunctionsTrainer) StartTraining(ctx context.Context, name string, target Target) (string, error) {
	running, err := s.client.ListExecutions(ctx, &sfn.ListExecutionsInput{
		StateMachineArn: aws.String(s.machine), StatusFilter: types.ExecutionStatusRunning,
	})
	if err != nil {
		return "", fmt.Errorf("list trainings for %s: %w", name, err)
	}
	for i := range running.Executions {
		if strings.HasPrefix(aws.ToString(running.Executions[i].Name), name+"-") {
			return "", ErrTrainingInProgress
		}
	}
	body, err := json.Marshal(map[string]string{"model": name, "program": target.Program, "dataset": target.Dataset, "unit": target.Unit})
	if err != nil {
		return "", fmt.Errorf("encode training %s: %w", name, err)
	}
	out, err := s.client.StartExecution(ctx, &sfn.StartExecutionInput{
		StateMachineArn: aws.String(s.machine), Name: aws.String(name + "-" + ulid.Make().String()), Input: aws.String(string(body)),
	})
	if err != nil {
		return "", fmt.Errorf("start training %s: %w", name, err)
	}
	return aws.ToString(out.ExecutionArn), nil
}
