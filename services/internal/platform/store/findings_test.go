package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/understand/check"
)

func TestListFindingsDecodesTheItems(t *testing.T) {
	prev := int64(3)
	fill := 0.92
	db := &fakeDynamo{items: []map[string]types.AttributeValue{{
		"pk": &types.AttributeValueMemberS{Value: "FINDING#retail#000002"}, "sk": &types.AttributeValueMemberS{Value: "not_empty:description"},
		"kind": &types.AttributeValueMemberS{Value: "not_empty"}, "column": &types.AttributeValueMemberS{Value: "description"},
		"source": &types.AttributeValueMemberS{Value: "built_in"}, "failing": &types.AttributeValueMemberN{Value: "4"},
		"rows": &types.AttributeValueMemberN{Value: "10"}, "share": &types.AttributeValueMemberN{Value: "0.4"},
		"examples": &types.AttributeValueMemberS{Value: `[{"invoice":"1"}]`}, "previous": &types.AttributeValueMemberN{Value: "3"},
		"fillable": &types.AttributeValueMemberN{Value: "0.92"}, "joined": &types.AttributeValueMemberS{Value: "customers"},
		"pinSql": &types.AttributeValueMemberS{Value: "SELECT 1"},
	}}}
	got, err := NewFindings(db, "t").ListFindings(context.Background(), "retail", 2)
	if err != nil {
		t.Fatal(err)
	}
	want := []check.Finding{{
		CheckID: "not_empty:description", Kind: "not_empty", Column: "description", Source: "built_in", Failing: 4, Rows: 10,
		Share: 0.4, Examples: []map[string]string{{"invoice": "1"}}, Previous: &prev, Fillable: &fill, Joined: "customers", PinSQL: "SELECT 1",
	}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if readS(db.query.ExpressionAttributeValues, ":pk") != "FINDING#retail#000002" {
		t.Fatalf("query %v", db.query.ExpressionAttributeValues)
	}
}

func TestAFindingWithReversalsCountsOnlyItsErrors(t *testing.T) {
	db := &fakeDynamo{items: []map[string]types.AttributeValue{{
		"pk": &types.AttributeValueMemberS{Value: "FINDING#nyc#000002"}, "sk": &types.AttributeValueMemberS{Value: "non_negative:total_amount"},
		"kind": &types.AttributeValueMemberS{Value: "non_negative"}, "column": &types.AttributeValueMemberS{Value: "total_amount"},
		"failing": &types.AttributeValueMemberN{Value: "128614"}, "rows": &types.AttributeValueMemberN{Value: "1000000"},
		"share": &types.AttributeValueMemberN{Value: "0.128614"}, "reversed": &types.AttributeValueMemberN{Value: "110939"},
	}}}
	got, err := NewFindings(db, "t").ListFindings(context.Background(), "nyc", 2)
	if err != nil || len(got) != 1 || got[0].Failing != 17_675 || got[0].Reversed != 110_939 || got[0].Share < 0.0176 || got[0].Share > 0.0177 {
		t.Fatalf("findings %+v %v", got, err)
	}
}

func TestListFindingsWrapsErrors(t *testing.T) {
	db := &fakeDynamo{err: errors.New("boom")}
	if _, err := NewFindings(db, "t").ListFindings(context.Background(), "retail", 1); err == nil {
		t.Fatal("want error")
	}
	bad := &fakeDynamo{items: []map[string]types.AttributeValue{{"sk": &types.AttributeValueMemberS{Value: "x"}, "examples": &types.AttributeValueMemberS{Value: "{"}}}}
	if _, err := NewFindings(bad, "t").ListFindings(context.Background(), "retail", 1); err == nil {
		t.Fatal("want decode error")
	}
}

func TestDisableInstallWritesADisabledMarker(t *testing.T) {
	db := newMemoryTable()
	s := NewApps(db, "t", "dev")
	if err := s.DisableInstall(context.Background(), Install{AppID: "data-insights", Version: "1.0.0"}); err != nil {
		t.Fatal(err)
	}
	list, err := s.ListInstalls(context.Background())
	if err != nil || len(list) != 1 || !list[0].Disabled || list[0].AppID != "data-insights" {
		t.Fatalf("list %v %v", list, err)
	}
	db.err = errors.New("boom")
	if err := s.DisableInstall(context.Background(), Install{AppID: "x"}); err == nil {
		t.Fatal("want error")
	}
}
