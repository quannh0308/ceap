package store

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestQuestionsRoundTrip(t *testing.T) {
	db := &fakeDynamo{}
	s := NewQuestions(db, "t")
	if _, _, ok, err := s.GetQuestions(context.Background(), "olist"); ok || err != nil {
		t.Fatalf("empty read ok=%v err=%v", ok, err)
	}
	at := time.Unix(100, 0).UTC()
	if err := s.PutQuestions(context.Background(), "olist", []byte(`{"Probes":3}`), at); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "QUESTIONS#olist" || readS(db.put.Item, "sk") != "LATEST" {
		t.Fatalf("item %v", db.put.Item)
	}
	db.item = db.put.Item
	body, got, ok, err := s.GetQuestions(context.Background(), "olist")
	if err != nil || !ok || string(body) != `{"Probes":3}` || !got.Equal(at) {
		t.Fatalf("body=%s at=%v ok=%v err=%v", body, got, ok, err)
	}
}

func TestQuestionsWrapErrors(t *testing.T) {
	db := &fakeDynamo{err: errors.New("boom"), putError: errors.New("boom")}
	s := NewQuestions(db, "t")
	if _, _, _, err := s.GetQuestions(context.Background(), "x"); err == nil {
		t.Error("read: no error")
	}
	if err := s.PutQuestions(context.Background(), "x", nil, time.Time{}); err == nil {
		t.Error("write: no error")
	}
}
