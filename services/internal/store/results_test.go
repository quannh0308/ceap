package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestPutResultKeepsTheFirst(t *testing.T) {
	db := &fakeDynamo{}
	r := Result{RunID: "r1", ActionID: "a1", ResultID: "a1", Kind: "answer", Answer: "5", Source: "person", CapturedAt: started}
	if err := NewResults(db, "t").PutResult(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "sk") != "ACTION#a1#RESULT" || readS(db.put.Item, "answer") != "5" || aws.ToString(db.put.ConditionExpression) != "attribute_not_exists(sk)" {
		t.Fatalf("put %+v", db.put)
	}
	db.putError = &types.ConditionalCheckFailedException{}
	if err := NewResults(db, "t").PutResult(context.Background(), r); !errors.Is(err, ErrAlreadyAnswered) {
		t.Fatalf("err = %v", err)
	}
	db.putError = errBoom
	if err := NewResults(db, "t").PutResult(context.Background(), r); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestGetResultReadsTheCapturedAnswer(t *testing.T) {
	ctx := context.Background()
	db := &fakeDynamo{}
	if _, found, err := NewResults(db, "t").GetResult(ctx, "r1", "a1"); found || err != nil {
		t.Fatalf("empty: %v %v", found, err)
	}
	db.item = map[string]types.AttributeValue{
		"kind": &types.AttributeValueMemberS{Value: "ask"}, "answer": &types.AttributeValueMemberS{Value: "red"},
		"source": &types.AttributeValueMemberS{Value: "person"}, "capturedAt": &types.AttributeValueMemberS{Value: "2026-12-09T11:02:00Z"},
	}
	r, found, err := NewResults(db, "t").GetResult(ctx, "r1", "a1")
	if err != nil || !found || r.Answer != "red" || r.CapturedAt.Hour() != 11 {
		t.Fatalf("got %+v %v %v", r, found, err)
	}
	db.item["capturedAt"] = &types.AttributeValueMemberS{Value: "later"}
	if _, _, err := NewResults(db, "t").GetResult(ctx, "r1", "a1"); err == nil {
		t.Fatal("expected a time error")
	}
	db.item["kind"] = &types.AttributeValueMemberN{Value: "1"}
	if _, _, err := NewResults(db, "t").GetResult(ctx, "r1", "a1"); err == nil {
		t.Fatal("expected a decode error")
	}
	db.err = errors.New("down")
	if _, _, err := NewResults(db, "t").GetResult(ctx, "r1", "a1"); err == nil {
		t.Fatal("expected a get error")
	}
}
