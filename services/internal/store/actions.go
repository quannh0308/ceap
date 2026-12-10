package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const StatusExecuted = "executed"

type Action struct {
	RunID, ActionID, ProgramID, GapID, Subject, Field, Kind, Status string
	Value, Source, ApprovedBy                                       string
	ProgramVersion                                                  int
	Confidence                                                      float64
	ExecutedAt                                                      time.Time
}

type actionItem struct {
	PK             string  `dynamodbav:"pk"`
	SK             string  `dynamodbav:"sk"`
	ProgramID      string  `dynamodbav:"programId"`
	ProgramVersion int     `dynamodbav:"programVersion"`
	GapID          string  `dynamodbav:"gapId"`
	Subject        string  `dynamodbav:"subject"`
	Field          string  `dynamodbav:"field"`
	Kind           string  `dynamodbav:"kind"`
	Status         string  `dynamodbav:"status"`
	Value          string  `dynamodbav:"value"`
	Confidence     float64 `dynamodbav:"confidence"`
	Source         string  `dynamodbav:"source"`
	ApprovedBy     string  `dynamodbav:"approvedBy"`
	ExecutedAt     string  `dynamodbav:"executedAt"`
}

type Actions struct {
	client DynamoAPI
	table  string
}

func NewActions(client DynamoAPI, table string) *Actions {
	return &Actions{client: client, table: table}
}

func ActionKey(actionID string) string { return "ACTION#" + actionID }

func (s *Actions) PutActions(ctx context.Context, items []Action) (int, error) {
	written := 0
	for i := range items {
		a := &items[i]
		av, err := attributevalue.MarshalMap(actionItem{
			PK: RunKey(a.RunID), SK: ActionKey(a.ActionID), ProgramID: a.ProgramID, ProgramVersion: a.ProgramVersion,
			GapID: a.GapID, Subject: a.Subject, Field: a.Field, Kind: a.Kind, Status: a.Status, Value: a.Value,
			Confidence: a.Confidence, Source: a.Source, ApprovedBy: a.ApprovedBy, ExecutedAt: a.ExecutedAt.UTC().Format(time.RFC3339),
		})
		if err != nil {
			return written, fmt.Errorf("encode action %s: %w", a.ActionID, err)
		}
		_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName: aws.String(s.table), Item: av, ConditionExpression: aws.String("attribute_not_exists(sk)"),
		})
		var exists *types.ConditionalCheckFailedException
		if errors.As(err, &exists) {
			continue
		}
		if err != nil {
			return written, fmt.Errorf("put action %s of run %s: %w", a.ActionID, a.RunID, err)
		}
		written++
	}
	return written, nil
}
