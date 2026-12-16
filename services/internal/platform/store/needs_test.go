package store

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/understand/need"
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

func TestNeedsOwner(t *testing.T) {
	db := &fakeDynamo{}
	s := NewNeeds(db, "t")
	o, err := s.GetOwner(context.Background(), "retail")
	if err != nil || o.Channel != need.ChannelCopy {
		t.Fatalf("default owner %+v %v", o, err)
	}
	want := need.Owner{Channel: need.ChannelWebhook, URL: "https://hooks.example.com/x", SecretName: "ceap/dev/dataset/retail/owner"}
	if err := s.PutOwner(context.Background(), "retail", want); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "sk") != "OWNER" {
		t.Fatalf("item %v", db.put.Item)
	}
	db.item = db.put.Item
	got, err := s.GetOwner(context.Background(), "retail")
	if err != nil {
		t.Fatal(err)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Error(diff)
	}
	db.items = append(db.items, db.put.Item)
	needs, _, err := s.ListNeeds(context.Background(), "retail")
	if err != nil || len(needs) != 0 {
		t.Fatalf("the owner item is listed as a need: %v %v", needs, err)
	}
	db.err = errors.New("boom")
	if _, err := s.GetOwner(context.Background(), "retail"); err == nil {
		t.Error("get owner: no error")
	}
}
