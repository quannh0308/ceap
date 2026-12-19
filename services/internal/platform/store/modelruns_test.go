package store

import (
	"context"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestModelRunsReadTheRecordsAFinderJobWrote(t *testing.T) {
	db := &fakeDynamo{items: []map[string]types.AttributeValue{{
		"pk": &types.AttributeValueMemberS{Value: "MODELRUN#nyc_yellow"}, "sk": &types.AttributeValueMemberS{Value: "VERSION#000003#forecast#jr_1"},
		"body": &types.AttributeValueMemberS{Value: `{"finder":"forecast"}`}, "at": &types.AttributeValueMemberS{Value: "2026-12-19T10:00:00Z"},
	}}}
	runs, err := NewBlobs(db, "t").ListModelRuns(context.Background(), "nyc_yellow", 3)
	if err != nil || len(runs) != 1 || string(runs[0]) != `{"finder":"forecast"}` {
		t.Fatalf("runs %s err %v", runs, err)
	}
	if v := db.query.ExpressionAttributeValues[":sk"].(*types.AttributeValueMemberS).Value; v != "VERSION#000003#" {
		t.Errorf("sk prefix %q", v)
	}
}
