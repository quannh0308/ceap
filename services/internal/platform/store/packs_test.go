package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
)

func TestPutPacksThenGetPacksRoundTrips(t *testing.T) {
	fake := &fakeDynamo{}
	repo := NewPacks(fake, "ceap-dev-state")
	choice := PackChoice{Packs: []string{"general@1.0.0", "bank@1.0.0"}, ConfirmedBy: "user-1", ConfirmedAt: time.Date(2026, 12, 15, 10, 0, 0, 0, time.UTC)}
	if err := repo.PutPacks(context.Background(), "paysim", choice); err != nil {
		t.Fatal(err)
	}
	if got := fake.put.Item["pk"].(*types.AttributeValueMemberS).Value; got != "PACKS#paysim" {
		t.Fatalf("pk = %v", got)
	}
	fake.item = fake.put.Item
	got, ok, err := repo.GetPacks(context.Background(), "paysim")
	if err != nil || !ok || !cmp.Equal(got, choice) {
		t.Fatalf("got %+v %v %v", got, ok, err)
	}
}

func TestGetPacksWithNoItemIsNotFound(t *testing.T) {
	_, ok, err := NewPacks(&fakeDynamo{}, "t").GetPacks(context.Background(), "olist")
	if ok || err != nil {
		t.Fatalf("ok = %v err = %v", ok, err)
	}
	if _, _, err := NewPacks(&fakeDynamo{err: errors.New("boom")}, "t").GetPacks(context.Background(), "x"); err == nil {
		t.Fatal("want an error")
	}
	if err := NewPacks(&fakeDynamo{putError: errors.New("boom")}, "t").PutPacks(context.Background(), "x", PackChoice{}); err == nil {
		t.Fatal("want a put error")
	}
}
