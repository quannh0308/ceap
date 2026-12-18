package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/lambda/types"
)

type LambdaInvoker interface {
	Invoke(ctx context.Context, in *lambda.InvokeInput, opts ...func(*lambda.Options)) (*lambda.InvokeOutput, error)
}

type LambdaMiner struct {
	Client   LambdaInvoker
	Function string
}

func (m LambdaMiner) MineLater(ctx context.Context, datasetID string) error {
	body, err := json.Marshal(mineQuestionsEvent{MineQuestions: datasetID})
	if err != nil {
		return fmt.Errorf("encode mine event of %s: %w", datasetID, err)
	}
	in := &lambda.InvokeInput{FunctionName: aws.String(m.Function), InvocationType: types.InvocationTypeEvent, Payload: body}
	if _, err := m.Client.Invoke(ctx, in); err != nil {
		return fmt.Errorf("start mining questions of %s: %w", datasetID, err)
	}
	return nil
}

// RemineLater starts the background check of every family's packs, and unless dryRun the mining of the stale ones.
func (m LambdaMiner) RemineLater(ctx context.Context, dryRun bool) error {
	body, err := json.Marshal(remineFamiliesEvent{RemineFamilies: &RemineEvent{DryRun: dryRun}})
	if err != nil {
		return fmt.Errorf("encode the re-mine event: %w", err)
	}
	in := &lambda.InvokeInput{FunctionName: aws.String(m.Function), InvocationType: types.InvocationTypeEvent, Payload: body}
	if _, err := m.Client.Invoke(ctx, in); err != nil {
		return fmt.Errorf("start the re-mine: %w", err)
	}
	return nil
}
