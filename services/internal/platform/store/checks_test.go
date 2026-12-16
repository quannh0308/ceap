package store

import (
	"context"
	"errors"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/understand/check"
)

func TestPutCheckThenListChecksRoundTrips(t *testing.T) {
	db := &fakeDynamo{}
	s := NewChecks(db, "t")
	c := check.Check{ID: "proposed:abc", Kind: "expected", Column: "quantity", Rule: "quantity < 0", Explain: "Returns.",
		Source: "proposed", Status: "accepted", Covers: "non_negative:quantity"}
	if err := s.PutCheck(context.Background(), "retail", c); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "CHECK#retail" || readS(db.put.Item, "sk") != "proposed:abc" {
		t.Fatalf("item %v", db.put.Item)
	}
	db.items = append(db.items, db.put.Item)
	got, err := s.ListChecks(context.Background(), "retail")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]check.Check{c}, got); diff != "" {
		t.Fatal(diff)
	}
}

func TestChecksWrapErrors(t *testing.T) {
	db := &fakeDynamo{err: errors.New("boom"), putError: errors.New("boom")}
	s := NewChecks(db, "t")
	if _, err := s.ListChecks(context.Background(), "retail"); err == nil {
		t.Fatal("list: no error")
	}
	if err := s.PutCheck(context.Background(), "retail", check.Check{ID: "x"}); err == nil {
		t.Fatal("put: no error")
	}
}
