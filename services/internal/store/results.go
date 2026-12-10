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

func (s *Results) GetResult(ctx context.Context, runID, actionID string) (Result, bool, error) {
	key := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: RunKey(runID)}, "sk": &types.AttributeValueMemberS{Value: ResultKey(actionID)},
	}
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: key})
	if err != nil {
		return Result{}, false, fmt.Errorf("get result of action %s: %w", actionID, err)
	}
	if len(out.Item) == 0 {
		return Result{}, false, nil
	}
	var item resultItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return Result{}, false, fmt.Errorf("decode result of action %s: %w", actionID, err)
	}
	at, err := time.Parse(time.RFC3339, item.CapturedAt)
	if err != nil {
		return Result{}, false, fmt.Errorf("decode result of action %s: %w", actionID, err)
	}
	return Result{RunID: runID, ActionID: actionID, ResultID: item.ResultID, Kind: item.Kind, Answer: item.Answer, Source: item.Source, CapturedAt: at}, true, nil
}
