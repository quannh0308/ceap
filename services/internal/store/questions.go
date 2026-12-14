package store

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const questionsSK = "LATEST"

type Questions struct {
	client NeedAPI
	table  string
}

type questionsItem struct {
	PK      string    `dynamodbav:"pk"`
	SK      string    `dynamodbav:"sk"`
	Result  string    `dynamodbav:"result"`
	MinedAt time.Time `dynamodbav:"minedAt"`
}

func NewQuestions(client NeedAPI, table string) *Questions {
	return &Questions{client: client, table: table}
}

func QuestionsKey(datasetID string) string {
	return "QUESTIONS#" + datasetID
}

func (s *Questions) PutQuestions(ctx context.Context, datasetID string, body []byte, minedAt time.Time) error {
	raw, err := attributevalue.MarshalMap(questionsItem{PK: QuestionsKey(datasetID), SK: questionsSK, Result: string(body), MinedAt: minedAt})
	if err != nil {
		return fmt.Errorf("encode questions of %s: %w", datasetID, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw}); err != nil {
		return fmt.Errorf("put questions of %s: %w", datasetID, err)
	}
	return nil
}

func (s *Questions) GetQuestions(ctx context.Context, datasetID string) (body []byte, minedAt time.Time, found bool, err error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: QuestionsKey(datasetID)}, "sk": &types.AttributeValueMemberS{Value: questionsSK}}})
	if err != nil {
		return nil, time.Time{}, false, fmt.Errorf("get questions of %s: %w", datasetID, err)
	}
	if len(out.Item) == 0 {
		return nil, time.Time{}, false, nil
	}
	var item questionsItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return nil, time.Time{}, false, fmt.Errorf("decode questions of %s: %w", datasetID, err)
	}
	return []byte(item.Result), item.MinedAt, true, nil
}
