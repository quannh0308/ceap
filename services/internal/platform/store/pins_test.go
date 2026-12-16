package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

func TestPinsAreWrittenOnce(t *testing.T) {
	db := &fakeDynamo{}
	s := NewPins(db, "t")
	if err := s.PutPin(context.Background(), "abc", []byte(`{"id":"abc"}`), time.Unix(5, 0)); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "PIN#abc" || readS(db.put.Item, "sk") != "V#1" || aws.ToString(db.put.ConditionExpression) != "attribute_not_exists(pk)" {
		t.Fatalf("put %+v", db.put)
	}
	db.item = db.put.Item
	db.putError = &types.ConditionalCheckFailedException{}
	if err := s.PutPin(context.Background(), "abc", []byte(`{}`), time.Unix(6, 0)); !errors.Is(err, pin.ErrExists) {
		t.Fatalf("second write = %v", err)
	}
	if body, ok, err := s.GetPin(context.Background(), "abc"); !ok || err != nil || string(body) != `{"id":"abc"}` {
		t.Fatalf("get %s %v %v", body, ok, err)
	}
}
