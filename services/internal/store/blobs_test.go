package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

func TestBlobsRoundTrip(t *testing.T) {
	db := &fakeDynamo{}
	s := NewBlobs(db, "t")
	if _, ok, err := s.GetBlob(context.Background(), "ROLLUP#olist", "PRODUCT"); ok || err != nil {
		t.Fatalf("empty read ok=%v err=%v", ok, err)
	}
	if err := s.PutBlob(context.Background(), "ROLLUP#olist", "PRODUCT", []byte(`{"rows":3}`), time.Unix(5, 0).UTC()); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "ROLLUP#olist" || readS(db.put.Item, "sk") != "PRODUCT" {
		t.Fatalf("item %v", db.put.Item)
	}
	db.item = db.put.Item
	body, ok, err := s.GetBlob(context.Background(), "ROLLUP#olist", "PRODUCT")
	if err != nil || !ok || string(body) != `{"rows":3}` {
		t.Fatalf("body=%s ok=%v err=%v", body, ok, err)
	}
}

func TestBlobsReadAnItemWrittenByAJob(t *testing.T) {
	db := &fakeDynamo{item: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "ROLLUP#x"}, "sk": &types.AttributeValueMemberS{Value: "PRODUCT"},
		"body": &types.AttributeValueMemberS{Value: `{"a":1}`}, "at": &types.AttributeValueMemberS{Value: "2026-12-14T10:00:00Z"},
	}}
	body, ok, err := NewBlobs(db, "t").GetBlob(context.Background(), "ROLLUP#x", "PRODUCT")
	if err != nil || !ok || string(body) != `{"a":1}` {
		t.Fatalf("body=%s ok=%v err=%v", body, ok, err)
	}
}

func TestBlobsWrapErrors(t *testing.T) {
	db := &fakeDynamo{err: errors.New("boom"), putError: errors.New("boom")}
	s := NewBlobs(db, "t")
	if _, _, err := s.GetBlob(context.Background(), "a", "b"); err == nil {
		t.Error("read: no error")
	}
	if err := s.PutBlob(context.Background(), "a", "b", nil, time.Time{}); err == nil {
		t.Error("write: no error")
	}
	bad := &fakeDynamo{item: map[string]types.AttributeValue{"at": &types.AttributeValueMemberBOOL{Value: true}}}
	if _, _, err := NewBlobs(bad, "t").GetBlob(context.Background(), "a", "b"); err == nil {
		t.Error("decode: no error")
	}
}
