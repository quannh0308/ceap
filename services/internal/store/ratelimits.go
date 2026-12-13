package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var ErrBadBucket = errors.New("the rate bucket item has no tokens or time")

type RateAPI interface {
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
}

type Bucket struct {
	Tokens    float64
	UpdatedAt time.Time
	Found     bool
}

type RateBuckets struct {
	client RateAPI
	table  string
	stage  string
}

func NewRateBuckets(client RateAPI, table, stage string) *RateBuckets {
	return &RateBuckets{client: client, table: table, stage: stage}
}

func (r *RateBuckets) bucketKey(id string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "RATE#" + r.stage}, "sk": &types.AttributeValueMemberS{Value: id},
	}
}

func (r *RateBuckets) ReadBucket(ctx context.Context, id string) (Bucket, error) {
	out, err := r.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(r.table), Key: r.bucketKey(id), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return Bucket{}, fmt.Errorf("read rate bucket %s: %w", id, err)
	}
	if out.Item == nil {
		return Bucket{}, nil
	}
	tokens, _ := out.Item["tokens"].(*types.AttributeValueMemberN)
	at, _ := out.Item["updatedAt"].(*types.AttributeValueMemberN)
	if tokens == nil || at == nil {
		return Bucket{}, fmt.Errorf("rate bucket %s: %w", id, ErrBadBucket)
	}
	t, err := strconv.ParseFloat(tokens.Value, 64)
	if err != nil {
		return Bucket{}, fmt.Errorf("rate bucket %s tokens: %w", id, err)
	}
	nanos, err := strconv.ParseInt(at.Value, 10, 64)
	if err != nil {
		return Bucket{}, fmt.Errorf("rate bucket %s time: %w", id, err)
	}
	return Bucket{Tokens: t, UpdatedAt: time.Unix(0, nanos), Found: true}, nil
}

func (r *RateBuckets) WriteBucket(ctx context.Context, id string, next, prev Bucket) (bool, error) {
	item := r.bucketKey(id)
	item["tokens"] = &types.AttributeValueMemberN{Value: strconv.FormatFloat(next.Tokens, 'f', -1, 64)}
	item["updatedAt"] = &types.AttributeValueMemberN{Value: strconv.FormatInt(next.UpdatedAt.UnixNano(), 10)}
	in := &dynamodb.PutItemInput{TableName: aws.String(r.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)")}
	if prev.Found {
		in.ConditionExpression = aws.String("updatedAt = :prev")
		in.ExpressionAttributeValues = map[string]types.AttributeValue{
			":prev": &types.AttributeValueMemberN{Value: strconv.FormatInt(prev.UpdatedAt.UnixNano(), 10)},
		}
	}
	_, err := r.client.PutItem(ctx, in)
	var raced *types.ConditionalCheckFailedException
	switch {
	case errors.As(err, &raced):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("write rate bucket %s: %w", id, err)
	}
	return true, nil
}
