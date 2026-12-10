package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestClaimRouteDayWritesOncePerDay(t *testing.T) {
	day := time.Date(2026, 12, 10, 15, 30, 0, 0, time.UTC)
	tests := []struct {
		name    string
		putErr  error
		claimed bool
		wantErr bool
	}{
		{name: "first today", claimed: true},
		{name: "already routed", putErr: &types.ConditionalCheckFailedException{}},
		{name: "store down", putErr: errors.New("boom"), wantErr: true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeDynamo{putError: tc.putErr}
			claimed, err := NewRoutes(f, "tbl").ClaimRouteDay(context.Background(), "data-fix", "2026-01-10", "a1", day)
			if (err != nil) != tc.wantErr || claimed != tc.claimed {
				t.Fatalf("claimed %v err %v", claimed, err)
			}
			if aws.ToString(f.put.ConditionExpression) != "attribute_not_exists(pk)" {
				t.Fatalf("condition %q", aws.ToString(f.put.ConditionExpression))
			}
			pk := f.put.Item["pk"].(*types.AttributeValueMemberS).Value
			sk := f.put.Item["sk"].(*types.AttributeValueMemberS).Value
			if pk != "ROUTE#data-fix#2026-01-10" || sk != "DAY#2026-12-10" {
				t.Fatalf("key %s %s", pk, sk)
			}
		})
	}
}
