package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
)

type costTable struct {
	*memoryTable
	updates []*dynamodb.UpdateItemInput
	fail    error
}

func (c *costTable) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	c.updates = append(c.updates, in)
	return &dynamodb.UpdateItemOutput{}, c.fail
}

func TestCostsWriteTheEstimateActualAndRefusalOnTheStepItem(t *testing.T) {
	db := &costTable{memoryTable: newMemoryTable()}
	c := NewCosts(db, "t")
	ctx := context.Background()
	if err := c.RecordEstimate(ctx, "DATASET#a", "VERSION#000001", "ingest", "r1", 0.44); err != nil {
		t.Fatal(err)
	}
	if err := c.RecordActual(ctx, "DATASET#a", "VERSION#000001", "ingest", 0.05, 410); err != nil {
		t.Fatal(err)
	}
	if err := c.RecordRefusal(ctx, "DATASET#a", "VERSION#000001", gate.BudgetRefused{Step: "profile", Unit: "u_x", Estimate: 0.44}, time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}
	if len(db.updates) != 4 || *db.updates[1].UpdateExpression != "SET costs.#s = :v REMOVE refusal" || db.updates[2].ExpressionAttributeNames["#s"] != "ingest" {
		t.Fatalf("updates %+v", db.updates)
	}
	if v := db.updates[3].ExpressionAttributeValues[":r"].(*types.AttributeValueMemberM).Value["estimateUsd"]; v.(*types.AttributeValueMemberN).Value != "0.440000" {
		t.Fatalf("refusal %+v", v)
	}
	db.fail = &types.ConditionalCheckFailedException{}
	if err := c.RecordActual(ctx, "DATASET#a", "VERSION#000001", "gone", 1, 1); err != nil {
		t.Fatalf("a step with no estimate is skipped: %v", err)
	}
	db.fail = errBoom
	if err := c.RecordEstimate(ctx, "DATASET#a", "VERSION#000001", "x", "r", 1); !errors.Is(err, errBoom) || !strings.Contains(err.Error(), "DATASET#a") {
		t.Fatalf("err %v", err)
	}
}
