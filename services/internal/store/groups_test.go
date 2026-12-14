package store

import (
	"context"
	"errors"
	"testing"
)

func TestGroupJoinsAddOnceAndReadBack(t *testing.T) {
	db := &fakeDynamo{}
	s := NewGroups(db, "t")
	if got, err := s.ReadConfirmed(context.Background(), "orders"); err != nil || len(got) != 0 {
		t.Fatalf("empty = %v %v", got, err)
	}
	if err := s.ConfirmJoin(context.Background(), "orders", "customers"); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "GROUP#orders" || readS(db.put.Item, "sk") != "JOINS" {
		t.Fatalf("item %v", db.put.Item)
	}
	db.item = db.put.Item
	if err := s.ConfirmJoin(context.Background(), "orders", "customers"); err != nil {
		t.Fatal(err)
	}
	db.item = db.put.Item
	got, err := s.ReadConfirmed(context.Background(), "orders")
	if err != nil || len(got) != 1 || got[0] != "customers" {
		t.Fatalf("joins = %v %v", got, err)
	}
}

func TestVectorsRoundTripAndWrapErrors(t *testing.T) {
	db := &fakeDynamo{}
	s := NewGroups(db, "t")
	if _, ok, err := s.GetVector(context.Background(), "k"); ok || err != nil {
		t.Fatalf("empty ok=%v err=%v", ok, err)
	}
	if err := s.PutVector(context.Background(), "k", []float32{0.5, 1}); err != nil {
		t.Fatal(err)
	}
	db.item = db.put.Item
	v, ok, err := s.GetVector(context.Background(), "k")
	if err != nil || !ok || len(v) != 2 || v[0] != 0.5 {
		t.Fatalf("v=%v ok=%v err=%v", v, ok, err)
	}
	bad := NewGroups(&fakeDynamo{err: errors.New("boom"), putError: errors.New("boom")}, "t")
	if _, _, err := bad.GetVector(context.Background(), "k"); err == nil {
		t.Error("get: no error")
	}
	if err := bad.ConfirmJoin(context.Background(), "a", "b"); err == nil {
		t.Error("confirm: no error")
	}
}
