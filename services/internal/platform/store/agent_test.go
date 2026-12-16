package store

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/agent"
)

type agentTable struct {
	puts    []*dynamodb.PutItemInput
	updates []*dynamodb.UpdateItemInput
	item    map[string]types.AttributeValue
	items   []map[string]types.AttributeValue
	err     error
}

func (a *agentTable) PutItem(_ context.Context, in *dynamodb.PutItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error) {
	a.puts = append(a.puts, in)
	return &dynamodb.PutItemOutput{}, a.err
}

func (a *agentTable) GetItem(context.Context, *dynamodb.GetItemInput, ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error) {
	return &dynamodb.GetItemOutput{Item: a.item}, a.err
}

func (a *agentTable) Query(context.Context, *dynamodb.QueryInput, ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error) {
	return &dynamodb.QueryOutput{Items: a.items}, a.err
}

func (a *agentTable) UpdateItem(_ context.Context, in *dynamodb.UpdateItemInput, _ ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error) {
	a.updates = append(a.updates, in)
	return &dynamodb.UpdateItemOutput{Attributes: a.item}, a.err
}

var agentConditionFailed = &types.ConditionalCheckFailedException{Message: aws.String("no")}

func TestAgentSettingsAreOffByDefault(t *testing.T) {
	table := &agentTable{}
	s := NewAgentStore(table, "t", "dev", 0.5)
	if on, err := s.ReadEnabled(context.Background()); err != nil || on {
		t.Fatalf("%v %v", on, err)
	}
	if err := s.WriteEnabled(context.Background(), true, "p1", time.Now()); err != nil || table.puts[0].Item["pk"].(*types.AttributeValueMemberS).Value != "AGENT#dev" {
		t.Fatalf("%v", err)
	}
	table.item = map[string]types.AttributeValue{"enabled": &types.AttributeValueMemberBOOL{Value: true}}
	if on, _ := s.ReadEnabled(context.Background()); !on || s.CapUSD() != 0.5 {
		t.Fatal("want on")
	}
}

func TestClaimItemIsConditional(t *testing.T) {
	table := &agentTable{}
	s := NewAgentStore(table, "t", "dev", 1)
	if ok, err := s.ClaimItem(context.Background(), "run-r1"); !ok || err != nil || aws.ToString(table.puts[0].ConditionExpression) != "attribute_not_exists(pk)" {
		t.Fatalf("%v %v", ok, err)
	}
	table.err = agentConditionFailed
	if ok, err := s.ClaimItem(context.Background(), "run-r1"); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	table.err = errors.New("boom")
	if _, err := s.ClaimItem(context.Background(), "run-r1"); err == nil {
		t.Fatal("want error")
	}
}

func TestSaveListAndDecideProposals(t *testing.T) {
	table := &agentTable{}
	s := NewAgentStore(table, "t", "dev", 1)
	p := agent.Proposal{ItemID: "run-r1", Cause: "gap_sql_error", Status: agent.StatusOpen}
	if err := s.SaveProposal(context.Background(), p); err != nil || table.puts[0].Item["sk"].(*types.AttributeValueMemberS).Value != "run-r1" {
		t.Fatalf("%v", err)
	}
	table.items = []map[string]types.AttributeValue{table.puts[0].Item}
	got, err := s.ListProposals(context.Background())
	if err != nil || len(got) != 1 || got[0].Cause != "gap_sql_error" {
		t.Fatalf("%+v %v", got, err)
	}
	table.item = table.puts[0].Item
	if _, err := s.DecideProposal(context.Background(), "run-r1", agent.StatusAccepted, "p1", time.Now()); err != nil {
		t.Fatal(err)
	}
	table.err = agentConditionFailed
	if _, err := s.DecideProposal(context.Background(), "run-r1", agent.StatusAccepted, "p1", time.Now()); !errors.Is(err, ErrProposalNotOpen) {
		t.Fatalf("%v", err)
	}
}

func TestReserveRefusesPastTheCap(t *testing.T) {
	table := &agentTable{}
	s := NewAgentStore(table, "t", "dev", 0.01)
	if ok, _ := s.Reserve(context.Background(), "2026-12-13", 0.02); ok || len(table.updates) != 0 {
		t.Fatal("over the cap")
	}
	if ok, err := s.Reserve(context.Background(), "2026-12-13", 0.001); !ok || err != nil || !strings.Contains(aws.ToString(table.updates[0].ConditionExpression), ":room") {
		t.Fatalf("%v %v", ok, err)
	}
	if err := s.Settle(context.Background(), "2026-12-13", -0.0005, 2); err != nil {
		t.Fatal(err)
	}
	table.err = agentConditionFailed
	if ok, err := s.Reserve(context.Background(), "2026-12-13", 0.001); ok || err != nil {
		t.Fatalf("%v %v", ok, err)
	}
	table.err = errors.New("boom")
	if _, err := s.Reserve(context.Background(), "d", 0.001); err == nil {
		t.Fatal("want error")
	}
	if err := s.Settle(context.Background(), "d", 0, 0); err == nil {
		t.Fatal("want error")
	}
}

func TestReadDayDecodesTheCounters(t *testing.T) {
	table := &agentTable{item: map[string]types.AttributeValue{"spentUsd": &types.AttributeValueMemberN{Value: "0.004"}, "modelCalls": &types.AttributeValueMemberN{Value: "3"}}}
	d, err := NewAgentStore(table, "t", "dev", 1).ReadDay(context.Background(), "2026-12-13")
	if err != nil || d.ModelCalls != 3 || d.SpentUSD != 0.004 {
		t.Fatalf("%+v %v", d, err)
	}
}
