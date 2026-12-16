package store

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/understand/check"
)

type CheckAPI interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
}

type Checks struct {
	client CheckAPI
	table  string
}

type checkItem struct {
	PK      string `dynamodbav:"pk"`
	ID      string `dynamodbav:"sk"`
	Kind    string `dynamodbav:"kind"`
	Column  string `dynamodbav:"column"`
	Rule    string `dynamodbav:"rule,omitempty"`
	Explain string `dynamodbav:"explain"`
	Source  string `dynamodbav:"source"`
	Status  string `dynamodbav:"status"`
	Covers  string `dynamodbav:"covers,omitempty"`
	Matches *int64 `dynamodbav:"matches,omitempty"`
	Rows    int64  `dynamodbav:"rows,omitempty"`
}

func NewChecks(client CheckAPI, table string) *Checks {
	return &Checks{client: client, table: table}
}

func CheckKey(datasetID string) string {
	return "CHECK#" + datasetID
}

func (s *Checks) ListChecks(ctx context.Context, datasetID string) ([]check.Check, error) {
	in := &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: CheckKey(datasetID)}},
		ConsistentRead:            aws.Bool(true),
	}
	var out []check.Check
	for {
		page, err := s.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list checks of %s: %w", datasetID, err)
		}
		for _, raw := range page.Items {
			var item checkItem
			if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
				return nil, fmt.Errorf("decode check of %s: %w", datasetID, err)
			}
			out = append(out, check.Check{ID: item.ID, Kind: item.Kind, Column: item.Column, Rule: item.Rule,
				Explain: item.Explain, Source: item.Source, Status: item.Status, Covers: item.Covers,
				Matches: item.Matches, Rows: item.Rows})
		}
		if len(page.LastEvaluatedKey) == 0 {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

func (s *Checks) PutCheck(ctx context.Context, datasetID string, c check.Check) error {
	item, err := attributevalue.MarshalMap(checkItem{PK: CheckKey(datasetID), ID: c.ID, Kind: c.Kind, Column: c.Column,
		Rule: c.Rule, Explain: c.Explain, Source: c.Source, Status: c.Status, Covers: c.Covers,
		Matches: c.Matches, Rows: c.Rows})
	if err != nil {
		return fmt.Errorf("encode check %s of %s: %w", c.ID, datasetID, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("put check %s of %s: %w", c.ID, datasetID, err)
	}
	return nil
}
