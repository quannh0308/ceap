package candidate

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
)

func putDrift(t *testing.T, db *fakeDynamo, program, day string, psi map[string]string) {
	t.Helper()
	m := map[string]types.AttributeValue{}
	for f, v := range psi {
		m[f] = &types.AttributeValueMemberN{Value: v}
	}
	item := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: DriftKey(program)}, "sk": &types.AttributeValueMemberS{Value: driftPrefix + day},
		"psi": &types.AttributeValueMemberM{Value: m},
	}
	if _, err := db.PutItem(context.Background(), &dynamodb.PutItemInput{Item: item}); err != nil {
		t.Fatal(err)
	}
}

func TestReadBoardCarriesTheNewestDriftSortedByPSI(t *testing.T) {
	db := newFakeDynamo()
	putDrift(t, db, "review-request", "2026-12-07", map[string]string{"price": "0.5"})
	putDrift(t, db, "review-request", "2026-12-14", map[string]string{"price": "0.05", "freight": "0.31", "items": "0.2"})
	board, err := NewRegistry(db, "t").ReadBoard(context.Background(), "review-request")
	if err != nil {
		t.Fatal(err)
	}
	want := &Drift{Week: "2026-12-14", Limit: 0.2, Features: []FeatureDrift{
		{Feature: "freight", PSI: 0.31, Drifted: true}, {Feature: "items", PSI: 0.2}, {Feature: "price", PSI: 0.05},
	}}
	if diff := cmp.Diff(want, board.Drift); diff != "" {
		t.Fatal(diff)
	}
}

func TestReadDriftIsNilBeforeTheFirstCheckAndWrapsErrors(t *testing.T) {
	db := newFakeDynamo()
	reg := NewRegistry(db, "t")
	got, err := reg.ReadDrift(context.Background(), "catalog-fill")
	if err != nil || got != nil {
		t.Fatalf("got %+v %v", got, err)
	}
	db.err = errors.New("boom")
	if _, err := reg.ReadDrift(context.Background(), "catalog-fill"); err == nil {
		t.Fatal("want error")
	}
	bad := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: DriftKey("x")}, "sk": &types.AttributeValueMemberS{Value: "WEEK#1"},
		"psi": &types.AttributeValueMemberS{Value: "not a map"},
	}
	db.err = nil
	_, _ = db.PutItem(context.Background(), &dynamodb.PutItemInput{Item: bad})
	if _, err := reg.ReadDrift(context.Background(), "x"); err == nil {
		t.Fatal("want decode error")
	}
}
