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

// Blobs keeps one JSON document per key: the rollup, customer and status items of the data home.
type Blobs struct {
	client NeedAPI
	table  string
}

type blobItem struct {
	PK   string    `dynamodbav:"pk"`
	SK   string    `dynamodbav:"sk"`
	Body string    `dynamodbav:"body"`
	At   time.Time `dynamodbav:"at"`
}

func NewBlobs(client NeedAPI, table string) *Blobs {
	return &Blobs{client: client, table: table}
}

func (s *Blobs) PutBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) error {
	raw, err := attributevalue.MarshalMap(blobItem{PK: pk, SK: sk, Body: string(body), At: at})
	if err != nil {
		return fmt.Errorf("encode %s/%s: %w", pk, sk, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw}); err != nil {
		return fmt.Errorf("put %s/%s: %w", pk, sk, err)
	}
	return nil
}

func (s *Blobs) GetBlob(ctx context.Context, pk, sk string) (body []byte, found bool, err error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}})
	if err != nil {
		return nil, false, fmt.Errorf("get %s/%s: %w", pk, sk, err)
	}
	if len(out.Item) == 0 {
		return nil, false, nil
	}
	var item blobItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return nil, false, fmt.Errorf("decode %s/%s: %w", pk, sk, err)
	}
	return []byte(item.Body), true, nil
}

// CreateBlob writes the document only when the key is absent; it says whether it wrote it.
func (s *Blobs) CreateBlob(ctx context.Context, pk, sk string, body []byte, at time.Time) (bool, error) {
	raw, err := attributevalue.MarshalMap(blobItem{PK: pk, SK: sk, Body: string(body), At: at})
	if err != nil {
		return false, fmt.Errorf("encode %s/%s: %w", pk, sk, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var taken *types.ConditionalCheckFailedException
	if errors.As(err, &taken) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("create %s/%s: %w", pk, sk, err)
	}
	return true, nil
}

// BlobCost sums the gated steps' estimates and settled costs kept on the item.
func (s *Blobs) BlobCost(ctx context.Context, pk, sk string) (estimate, actual float64, err error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}})
	if err != nil {
		return 0, 0, fmt.Errorf("get the cost of %s/%s: %w", pk, sk, err)
	}
	var item struct {
		Costs map[string]struct {
			Estimate float64 `dynamodbav:"estimateUsd"`
			Actual   float64 `dynamodbav:"actualUsd"`
		} `dynamodbav:"costs"`
	}
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return 0, 0, fmt.Errorf("decode the cost of %s/%s: %w", pk, sk, err)
	}
	for _, c := range item.Costs {
		estimate, actual = estimate+c.Estimate, actual+c.Actual
	}
	return estimate, actual, nil
}
