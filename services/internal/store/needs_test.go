package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/need"
)

func TestNeedsRoundTrip(t *testing.T) {
	db := &fakeDynamo{}
	s := NewNeeds(db, "t")
	n := need.Need{ID: "proposed:category", Source: need.SourceProposed, What: "product category", Why: "w", Status: need.StatusProposed,
		Effect: need.Effect{Text: "Not measured: proposed by the language model."}, Suggested: &need.Suggestion{Column: "category", Type: "string"}}
	if err := s.PutNeed(context.Background(), "retail", n); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "NEED#retail" || readS(db.put.Item, "sk") != "proposed:category" {
		t.Fatalf("item %v", db.put.Item)
	}
	db.items = append(db.items, db.put.Item)
	r := need.Request{NeedID: "template:contact", Channel: need.ChannelCopy, Status: need.RequestOpen, SentAt: time.Unix(100, 0).UTC(), UpdatedBy: "ana",
		What: "customer email or phone number", Rows: 1067371, Unlocks: []string{"review-request", "ask"}}
	if err := s.PutRequest(context.Background(), "retail", r); err != nil {
		t.Fatal(err)
	}
	db.items = append(db.items, db.put.Item)
	needs, requests, err := s.ListNeeds(context.Background(), "retail")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff([]need.Need{n}, needs); diff != "" {
		t.Error(diff)
	}
	if diff := cmp.Diff([]need.Request{r}, requests); diff != "" {
		t.Error(diff)
	}
}

func TestNeedsWrapErrors(t *testing.T) {
	db := &fakeDynamo{err: errors.New("boom"), putError: errors.New("boom")}
	s := NewNeeds(db, "t")
	if _, _, err := s.ListNeeds(context.Background(), "retail"); err == nil {
		t.Error("list: no error")
	}
	if err := s.PutNeed(context.Background(), "retail", need.Need{ID: "x"}); err == nil {
		t.Error("put: no error")
	}
}
