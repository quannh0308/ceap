package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
)

type describer interface {
	DescribeExecution(ctx context.Context, in *sfn.DescribeExecutionInput, opts ...func(*sfn.Options)) (*sfn.DescribeExecutionOutput, error)
}

// recipeExecutions reads a recipe flow execution by its name; prefix is the execution ARN up to the flow name,
// arn:aws:states:<region>:<account>:execution:ceap-<stage>-recipe-.
type recipeExecutions struct {
	api    describer
	prefix string
}

// Running looks under the slot's own flow, or under every flow for a slot written before slots named theirs.
// An execution that no flow has is not running.
func (e recipeExecutions) Running(ctx context.Context, flow, execution string) (bool, error) {
	flows := []string{flow}
	if flow == "" {
		flows = flows[:0]
		for f := range mr.Flows {
			flows = append(flows, f)
		}
		sort.Strings(flows)
	}
	for _, f := range flows {
		out, err := e.api.DescribeExecution(ctx, &sfn.DescribeExecutionInput{ExecutionArn: aws.String(e.prefix + f + ":" + execution)})
		var missing *sfntypes.ExecutionDoesNotExist
		if errors.As(err, &missing) {
			continue
		}
		if err != nil {
			return false, fmt.Errorf("read the %s execution %s: %w", f, execution, err)
		}
		return out.Status == sfntypes.ExecutionStatusRunning, nil
	}
	return false, nil
}

// Input is the flow input an execution started with.
func (e recipeExecutions) Input(ctx context.Context, executionArn string) (mr.FlowInput, error) {
	out, err := e.api.DescribeExecution(ctx, &sfn.DescribeExecutionInput{ExecutionArn: aws.String(executionArn)})
	if err != nil {
		return mr.FlowInput{}, fmt.Errorf("read the execution %s: %w", executionArn, err)
	}
	var in mr.FlowInput
	if err := json.Unmarshal([]byte(aws.ToString(out.Input)), &in); err != nil {
		return mr.FlowInput{}, fmt.Errorf("read the input of %s: %w", executionArn, err)
	}
	return in, nil
}
