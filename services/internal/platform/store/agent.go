package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/agent"
)

const DefaultAgentBudgetUSD = 0.25

var ErrProposalNotOpen = errors.New("the proposal is not open")

type AgentStore struct {
	client DynamoAPI
	table  string
	stage  string
	capUSD float64
}

type AgentDay struct {
	SpentUSD   float64 `dynamodbav:"spentUsd"`
	ModelCalls int     `dynamodbav:"modelCalls"`
	ToolCalls  int     `dynamodbav:"toolCalls"`
}

func NewAgentStore(client DynamoAPI, table, stage string, capUSD float64) *AgentStore {
	return &AgentStore{client: client, table: table, stage: stage, capUSD: capUSD}
}

func (s *AgentStore) CapUSD() float64 { return s.capUSD }

func (s *AgentStore) key(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}
}

func (s *AgentStore) settingsKey() map[string]types.AttributeValue {
	return s.key("AGENT#"+s.stage, "SETTINGS")
}

func (s *AgentStore) ReadEnabled(ctx context.Context) (bool, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: s.settingsKey(), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return false, fmt.Errorf("read agent settings: %w", err)
	}
	on, ok := out.Item["enabled"].(*types.AttributeValueMemberBOOL)
	return ok && on.Value, nil
}

func (s *AgentStore) WriteEnabled(ctx context.Context, on bool, actor string, at time.Time) error {
	item := s.settingsKey()
	item["enabled"] = &types.AttributeValueMemberBOOL{Value: on}
	item["changedBy"] = &types.AttributeValueMemberS{Value: actor}
	item["changedAt"] = &types.AttributeValueMemberS{Value: at.UTC().Format(time.RFC3339)}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("write agent settings: %w", err)
	}
	return nil
}

func (s *AgentStore) ClaimItem(ctx context.Context, itemID string) (bool, error) {
	item := s.key("PROPOSAL#"+s.stage, itemID)
	item["status"] = &types.AttributeValueMemberS{Value: agent.StatusAnalysing}
	item["itemId"] = &types.AttributeValueMemberS{Value: itemID}
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim item %s: %w", itemID, err)
	}
	return true, nil
}

func (s *AgentStore) SaveProposal(ctx context.Context, p agent.Proposal) error {
	item, err := attributevalue.MarshalMap(p)
	if err != nil {
		return fmt.Errorf("encode proposal %s: %w", p.ItemID, err)
	}
	for k, v := range s.key("PROPOSAL#"+s.stage, p.ItemID) {
		item[k] = v
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("save proposal %s: %w", p.ItemID, err)
	}
	return nil
}

func (s *AgentStore) ListProposals(ctx context.Context) ([]agent.Proposal, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName: aws.String(s.table), KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: "PROPOSAL#" + s.stage}},
	})
	if err != nil {
		return nil, fmt.Errorf("list proposals: %w", err)
	}
	items := []agent.Proposal{}
	if err := attributevalue.UnmarshalListOfMaps(out.Items, &items); err != nil {
		return nil, fmt.Errorf("decode proposals: %w", err)
	}
	return items, nil
}

func (s *AgentStore) DecideProposal(ctx context.Context, itemID, status, actor string, at time.Time) (agent.Proposal, error) {
	out, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.key("PROPOSAL#"+s.stage, itemID),
		ConditionExpression:      aws.String("#s = :open"),
		UpdateExpression:         aws.String("SET #s = :status, decidedBy = :by, decidedAt = :at"),
		ExpressionAttributeNames: map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":open": &types.AttributeValueMemberS{Value: agent.StatusOpen}, ":status": &types.AttributeValueMemberS{Value: status},
			":by": &types.AttributeValueMemberS{Value: actor}, ":at": &types.AttributeValueMemberS{Value: at.UTC().Format(time.RFC3339Nano)},
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return agent.Proposal{}, fmt.Errorf("decide %s: %w", itemID, ErrProposalNotOpen)
	}
	if err != nil {
		return agent.Proposal{}, fmt.Errorf("decide %s: %w", itemID, err)
	}
	var p agent.Proposal
	if err := attributevalue.UnmarshalMap(out.Attributes, &p); err != nil {
		return agent.Proposal{}, fmt.Errorf("decode proposal %s: %w", itemID, err)
	}
	return p, nil
}

func (s *AgentStore) Reserve(ctx context.Context, day string, usd float64) (bool, error) {
	if usd > s.capUSD {
		return false, nil
	}
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.key("AGENTBUDGET#"+s.stage, day),
		ConditionExpression: aws.String("attribute_not_exists(spentUsd) OR spentUsd <= :room"),
		UpdateExpression:    aws.String("ADD spentUsd :usd, modelCalls :one"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":usd": formatNumber(usd), ":one": &types.AttributeValueMemberN{Value: "1"}, ":room": formatNumber(s.capUSD - usd),
		},
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reserve agent budget: %w", err)
	}
	return true, nil
}

func (s *AgentStore) Settle(ctx context.Context, day string, delta float64, toolCalls int) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.key("AGENTBUDGET#"+s.stage, day),
		UpdateExpression:          aws.String("ADD spentUsd :d, toolCalls :t"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":d": formatNumber(delta), ":t": &types.AttributeValueMemberN{Value: strconv.Itoa(toolCalls)}},
	})
	if err != nil {
		return fmt.Errorf("settle agent budget: %w", err)
	}
	return nil
}

func (s *AgentStore) ReadDay(ctx context.Context, day string) (AgentDay, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: s.key("AGENTBUDGET#"+s.stage, day)})
	if err != nil {
		return AgentDay{}, fmt.Errorf("read agent budget %s: %w", day, err)
	}
	var d AgentDay
	if err := attributevalue.UnmarshalMap(out.Item, &d); err != nil {
		return AgentDay{}, fmt.Errorf("decode agent budget %s: %w", day, err)
	}
	return d, nil
}

func formatNumber(v float64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatFloat(v, 'f', 8, 64)}
}
