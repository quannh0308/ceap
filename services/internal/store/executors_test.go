package store

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/google/go-cmp/cmp"
)

func sampleExecutorConfig() ExecutorConfig {
	return ExecutorConfig{
		ProgramID: "review-request", Kind: "ask", Approvers: []string{"mia"}, ApproverIDs: []string{"sub-mia"}, UpdatedAt: started,
		Channels: map[string]Channel{"email": {Enabled: true, From: "asks@shop.example", Contacts: &Contacts{Dataset: "c", Key: "k", Address: "a"}}},
	}
}

func TestExecutorConfigSurvivesARoundTrip(t *testing.T) {
	db := &fakeDynamo{}
	s := NewExecutors(db, "t")
	if err := s.PutExecutorConfig(context.Background(), sampleExecutorConfig()); err != nil {
		t.Fatal(err)
	}
	if readS(db.put.Item, "pk") != "PROGRAM#review-request" || readS(db.put.Item, "sk") != "EXECUTOR#ask" {
		t.Fatalf("item %v", db.put.Item)
	}
	db.item = db.put.Item
	got, err := s.GetExecutorConfig(context.Background(), "review-request", "ask")
	if diff := cmp.Diff(sampleExecutorConfig(), got); err != nil || diff != "" {
		t.Fatalf("err %v, round trip (-want +got):\n%s", err, diff)
	}
}

func TestExecutorConfigErrors(t *testing.T) {
	if _, err := NewExecutors(&fakeDynamo{}, "t").GetExecutorConfig(context.Background(), "p", "ask"); !errors.Is(err, ErrExecutorNotConnected) {
		t.Fatalf("err = %v", err)
	}
	if _, err := NewExecutors(&fakeDynamo{err: errBoom}, "t").GetExecutorConfig(context.Background(), "p", "ask"); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	bad := map[string]types.AttributeValue{"updatedAt": &types.AttributeValueMemberS{Value: "now"}}
	if _, err := NewExecutors(&fakeDynamo{item: bad}, "t").GetExecutorConfig(context.Background(), "p", "ask"); err == nil {
		t.Fatal("a bad time must fail")
	}
	wrong := map[string]types.AttributeValue{"channels": &types.AttributeValueMemberS{Value: "x"}}
	if _, err := NewExecutors(&fakeDynamo{item: wrong}, "t").GetExecutorConfig(context.Background(), "p", "ask"); err == nil {
		t.Fatal("a bad item must fail")
	}
	if err := NewExecutors(&fakeDynamo{putError: errBoom}, "t").PutExecutorConfig(context.Background(), sampleExecutorConfig()); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestExecutorConfigKeepsTheReplaySwitch(t *testing.T) {
	db := &fakeDynamo{}
	s := NewExecutors(db, "t")
	cfg := sampleExecutorConfig()
	cfg.Replay = Replay{Enabled: true, OrganicFactor: 0.1}
	if err := s.PutExecutorConfig(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	db.item = db.put.Item
	got, err := s.GetExecutorConfig(context.Background(), "review-request", "ask")
	if err != nil || got.Replay != cfg.Replay {
		t.Fatalf("replay %+v, err %v", got.Replay, err)
	}
}
