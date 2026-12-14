package store

import (
	"context"
	"fmt"
	"slices"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// Groups holds the joins a person confirmed for a dataset's group and the cached column embeddings.
type Groups struct {
	client NeedAPI
	table  string
}

type joinsItem struct {
	PK    string   `dynamodbav:"pk"`
	SK    string   `dynamodbav:"sk"`
	Joins []string `dynamodbav:"joins"`
}

type vectorItem struct {
	PK     string    `dynamodbav:"pk"`
	SK     string    `dynamodbav:"sk"`
	Vector []float32 `dynamodbav:"vector"`
}

func NewGroups(client NeedAPI, table string) *Groups {
	return &Groups{client: client, table: table}
}

func (s *Groups) readItem(ctx context.Context, pk, sk string, out any) (bool, error) {
	got, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}})
	if err != nil {
		return false, fmt.Errorf("get %s: %w", pk, err)
	}
	if len(got.Item) == 0 {
		return false, nil
	}
	return true, attributevalue.UnmarshalMap(got.Item, out)
}

func (s *Groups) putItem(ctx context.Context, item any) error {
	raw, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("encode item: %w", err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw}); err != nil {
		return fmt.Errorf("put item: %w", err)
	}
	return nil
}

func (s *Groups) ReadConfirmed(ctx context.Context, datasetID string) ([]string, error) {
	var item joinsItem
	if _, err := s.readItem(ctx, "GROUP#"+datasetID, "JOINS", &item); err != nil {
		return nil, fmt.Errorf("read joins of %s: %w", datasetID, err)
	}
	return item.Joins, nil
}

func (s *Groups) ConfirmJoin(ctx context.Context, datasetID, joined string) error {
	joins, err := s.ReadConfirmed(ctx, datasetID)
	if err != nil {
		return err
	}
	if !slices.Contains(joins, joined) {
		joins = append(joins, joined)
	}
	if err := s.putItem(ctx, joinsItem{PK: "GROUP#" + datasetID, SK: "JOINS", Joins: joins}); err != nil {
		return fmt.Errorf("confirm join %s of %s: %w", joined, datasetID, err)
	}
	return nil
}

func (s *Groups) GetVector(ctx context.Context, key string) (vec []float32, found bool, err error) {
	var item vectorItem
	found, err = s.readItem(ctx, "EMBED#"+key, "TITAN", &item)
	return item.Vector, found, err
}

func (s *Groups) PutVector(ctx context.Context, key string, v []float32) error {
	return s.putItem(ctx, vectorItem{PK: "EMBED#" + key, SK: "TITAN", Vector: v})
}
