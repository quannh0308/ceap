package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type rateDynamo struct {
	item map[string]types.AttributeValue
	err  error
}

func (f *rateDynamo) GetItem(_ context.Context, _ *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: f.item}, f.err
}

func (f *rateDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	fresh := *in.ConditionExpression == "attribute_not_exists(pk)"
	if fresh != (f.item == nil) || !fresh && readValue(numAsString(f.item["updatedAt"])) != readValue(numAsString(in.ExpressionAttributeValues[":prev"])) {
		return nil, &types.ConditionalCheckFailedException{}
	}
	f.item = in.Item
	return &dynamodb.PutItemOutput{}, nil
}

func numAsString(v types.AttributeValue) *types.AttributeValueMemberS {
	n, ok := v.(*types.AttributeValueMemberN)
	if !ok {
		return nil
	}
	return &types.AttributeValueMemberS{Value: n.Value}
}

func TestRateBucketsWriteOnlyOverTheBucketTheyRead(t *testing.T) {
	db := &rateDynamo{}
	r := NewRateBuckets(db, "ceap-dev-state", "dev")
	b, err := r.ReadBucket(context.Background(), "slack-ask#slack")
	if err != nil || b.Found {
		t.Fatalf("empty bucket %+v %v", b, err)
	}
	now := time.Unix(100, 5)
	if ok, err := r.WriteBucket(context.Background(), "slack-ask#slack", Bucket{Tokens: 0.5, UpdatedAt: now}, b); !ok || err != nil {
		t.Fatalf("first write %v %v", ok, err)
	}
	if pk := readValue(db.item["pk"].(*types.AttributeValueMemberS)); pk != "RATE#dev" {
		t.Fatalf("pk %s", pk)
	}
	got, err := r.ReadBucket(context.Background(), "slack-ask#slack")
	if err != nil || !got.Found || got.Tokens != 0.5 || !got.UpdatedAt.Equal(now) {
		t.Fatalf("read back %+v %v", got, err)
	}
	if ok, _ := r.WriteBucket(context.Background(), "slack-ask#slack", Bucket{Tokens: 1, UpdatedAt: now.Add(time.Second)}, b); ok {
		t.Fatal("a write over a stale read won")
	}
	if ok, _ := r.WriteBucket(context.Background(), "slack-ask#slack", Bucket{Tokens: 1, UpdatedAt: now.Add(time.Second)}, got); !ok {
		t.Fatal("a write over the current read lost")
	}
}

func TestRateBucketsReportErrors(t *testing.T) {
	r := NewRateBuckets(&rateDynamo{err: errors.New("down")}, "t", "dev")
	if _, err := r.ReadBucket(context.Background(), "x"); err == nil {
		t.Fatal("read error hidden")
	}
	if _, err := r.WriteBucket(context.Background(), "x", Bucket{}, Bucket{}); err == nil {
		t.Fatal("write error hidden")
	}
	bad := NewRateBuckets(&rateDynamo{item: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "RATE#dev"}}}, "t", "dev")
	if _, err := bad.ReadBucket(context.Background(), "x"); !errors.Is(err, ErrBadBucket) {
		t.Fatalf("bad item %v", err)
	}
}
