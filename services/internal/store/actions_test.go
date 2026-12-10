package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type conditionalDynamo struct {
	fakeDynamo
	keys map[[2]string]bool
	puts int
}

func (f *conditionalDynamo) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	f.puts++
	if f.putError != nil {
		return nil, f.putError
	}
	k := keyOf(in.Item)
	if f.keys[k] && aws.ToString(in.ConditionExpression) == "attribute_not_exists(sk)" {
		return nil, &types.ConditionalCheckFailedException{}
	}
	f.keys[k] = true
	f.put = in
	return &dynamodb.PutItemOutput{}, nil
}

func sampleAction(id string) Action {
	return Action{
		RunID: sampleRun().RunID, ActionID: id, ProgramID: "catalog-fill", ProgramVersion: 3, GapID: "g" + id, Subject: "22142",
		Field: "description", Kind: "auto_fill", Status: StatusExecuted, Value: "ZINC LACE BOX", Confidence: 0.9231,
		Source: "lookup_same_key:12 rows", ApprovedBy: "user-sub", ExecutedAt: started,
	}
}

func TestPutActionsWritesEachIDOnce(t *testing.T) {
	db := &conditionalDynamo{keys: map[[2]string]bool{}}
	actions := NewActions(db, "t")
	n, err := actions.PutActions(context.Background(), []Action{sampleAction("a1"), sampleAction("a2")})
	if err != nil || n != 2 {
		t.Fatalf("written %d, err %v", n, err)
	}
	if readS(db.put.Item, "pk") != "RUN#"+sampleRun().RunID || readS(db.put.Item, "sk") != "ACTION#a2" || readS(db.put.Item, "executedAt") != "2026-12-09T10:00:00Z" {
		t.Fatalf("item %v", db.put.Item)
	}
	n, err = actions.PutActions(context.Background(), []Action{sampleAction("a1"), sampleAction("a3")})
	if err != nil || n != 1 || len(db.keys) != 3 {
		t.Fatalf("a retry wrote %d new items, err %v, %d stored", n, err, len(db.keys))
	}
	db.putError = errBoom
	if _, err := actions.PutActions(context.Background(), []Action{sampleAction("a4")}); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}
