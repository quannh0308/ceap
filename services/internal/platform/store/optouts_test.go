package store

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
)

type optOutDynamo struct {
	fakeDynamo
	stored     map[[2]string]bool
	batches    int
	unprocess  int
	batchError error
}

func (f *optOutDynamo) BatchGetItem(_ context.Context, in *dynamodb.BatchGetItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error) {
	f.batches++
	if f.batchError != nil {
		return nil, f.batchError
	}
	req := in.RequestItems["t"]
	out := &dynamodb.BatchGetItemOutput{Responses: map[string][]map[string]types.AttributeValue{}}
	if f.unprocess > 0 {
		f.unprocess--
		out.UnprocessedKeys = map[string]types.KeysAndAttributes{"t": req}
		return out, nil
	}
	for _, k := range req.Keys {
		if f.stored[keyOf(k)] {
			out.Responses["t"] = append(out.Responses["t"], map[string]types.AttributeValue{"pk": k["pk"]})
		}
	}
	return out, nil
}

func TestPutOptOutWritesTheScope(t *testing.T) {
	db := &optOutDynamo{}
	s := NewOptOuts(db, "t")
	if err := s.PutOptOut(context.Background(), "p1", "review-request", "a1", started); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "OPTOUT#p1" || readS(db.put.Item, "sk") != "PROGRAM#review-request" || readS(db.put.Item, "createdAt") != "2026-12-09T10:00:00Z" {
		t.Fatalf("item %v", db.put.Item)
	}
	if err := s.PutOptOut(context.Background(), "p1", "", "a1", started); err != nil || readS(db.put.Item, "sk") != "ALL" {
		t.Fatalf("err %v, item %v", err, db.put.Item)
	}
	db.putError = errBoom
	if err := s.PutOptOut(context.Background(), "p1", "", "a1", time.Now()); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestFindOptedOutReadsBothScopesInBatches(t *testing.T) {
	db := &optOutDynamo{stored: map[[2]string]bool{{"OPTOUT#p1", "PROGRAM#rr"}: true, {"OPTOUT#p70", "ALL"}: true, {"OPTOUT#p2", "PROGRAM#other"}: true}, unprocess: 1}
	persons := []string{"p1", "p2"}
	for i := range 80 {
		persons = append(persons, fmt.Sprintf("p%d", i), "p1")
	}
	got, err := NewOptOuts(db, "t").FindOptedOut(context.Background(), "rr", persons)
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(map[string]bool{"p1": true, "p70": true}, got); diff != "" || db.batches != 3 {
		t.Fatalf("batches %d, opted out (-want +got):\n%s", db.batches, diff)
	}
}

func TestFindOptedOutErrors(t *testing.T) {
	if _, err := NewOptOuts(&optOutDynamo{batchError: errBoom}, "t").FindOptedOut(context.Background(), "rr", []string{"p"}); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	stuck := &optOutDynamo{unprocess: batchRetries}
	if _, err := NewOptOuts(stuck, "t").FindOptedOut(context.Background(), "rr", []string{"p"}); !errors.Is(err, ErrOptOutsUnread) {
		t.Fatalf("err = %v", err)
	}
}
