package store

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type spendTable struct {
	*memoryTable
	micro int64
}

func (s *spendTable) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	add, _ := strconv.ParseInt(in.ExpressionAttributeValues[":n"].(*types.AttributeValueMemberN).Value, 10, 64)
	s.micro += add
	id := in.Key["pk"].(*types.AttributeValueMemberS).Value + "|" + in.Key["sk"].(*types.AttributeValueMemberS).Value
	s.items[id] = map[string]types.AttributeValue{"microUsd": &types.AttributeValueMemberN{Value: strconv.FormatInt(s.micro, 10)}}
	return &dynamodb.UpdateItemOutput{}, nil
}

func (s *spendTable) GetItem(_ context.Context, in *dynamodb.GetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	if s.err != nil {
		return nil, s.err
	}
	id := in.Key["pk"].(*types.AttributeValueMemberS).Value + "|" + in.Key["sk"].(*types.AttributeValueMemberS).Value
	return &dynamodb.GetItemOutput{Item: s.items[id]}, nil
}

func TestSpendAddsUpPerProgramAndDay(t *testing.T) {
	db := &spendTable{memoryTable: newMemoryTable()}
	s := NewSpend(db, "t")
	ctx := context.Background()
	day := time.Date(2026, 12, 13, 15, 0, 0, 0, time.UTC)
	if got, err := s.ReadSpend(ctx, "catalog-fill", day); err != nil || got != 0 {
		t.Fatalf("empty spend %v %v", got, err)
	}
	for _, usd := range []float64{0.00012, 0.0002, 0} {
		if err := s.AddSpend(ctx, "catalog-fill", day, usd); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.ReadSpend(ctx, "catalog-fill", day)
	if err != nil || got != 0.00032 {
		t.Fatalf("spend %v err %v", got, err)
	}
	if _, ok := db.items["BUDGET#catalog-fill#api_spend|DAY#2026-12-13"]; !ok || SpendKey("x") != "BUDGET#x#api_spend" {
		t.Fatalf("items %v", db.items)
	}
	db.err = errBoom
	if _, err := s.ReadSpend(ctx, "catalog-fill", day); !errors.Is(err, errBoom) {
		t.Fatalf("read err %v", err)
	}
	if err := s.AddSpend(ctx, "catalog-fill", day, 1); !errors.Is(err, errBoom) {
		t.Fatalf("add err %v", err)
	}
}
