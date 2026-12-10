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

var ErrAlreadyAnswered = errors.New("already_answered")

type Result struct {
	RunID, ActionID, ResultID, Kind, Answer, Source string
	CapturedAt                                      time.Time
}

type resultItem struct {
	PK         string `dynamodbav:"pk"`
	SK         string `dynamodbav:"sk"`
	ResultID   string `dynamodbav:"resultId"`
	Kind       string `dynamodbav:"kind"`
	Answer     string `dynamodbav:"answer"`
	Source     string `dynamodbav:"source"`
	CapturedAt string `dynamodbav:"capturedAt"`
}

type Results struct {
	client DynamoAPI
	table  string
}

func NewResults(client DynamoAPI, table string) *Results {
	return &Results{client: client, table: table}
}

func ResultKey(actionID string) string { return ActionKey(actionID) + ResultSuffix }

func (s *Results) PutResult(ctx context.Context, r Result) error {
	av, err := attributevalue.MarshalMap(resultItem{
		PK: RunKey(r.RunID), SK: ResultKey(r.ActionID), ResultID: r.ResultID, Kind: r.Kind, Answer: r.Answer,
		Source: r.Source, CapturedAt: r.CapturedAt.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("encode result of action %s: %w", r.ActionID, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: av, ConditionExpression: aws.String("attribute_not_exists(sk)"),
	})
	var exists *types.ConditionalCheckFailedException
	if errors.As(err, &exists) {
		return fmt.Errorf("result of action %s: %w", r.ActionID, ErrAlreadyAnswered)
	}
	if err != nil {
		return fmt.Errorf("put result of action %s: %w", r.ActionID, err)
	}
	return nil
}
