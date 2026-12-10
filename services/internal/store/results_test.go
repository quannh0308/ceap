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
