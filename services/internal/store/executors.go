package store

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

var ErrExecutorNotConnected = errors.New("executor_not_connected")

type Contacts struct {
	Dataset string `dynamodbav:"dataset"`
	Key     string `dynamodbav:"key"`
	Address string `dynamodbav:"address"`
}

type Channel struct {
	Enabled   bool      `dynamodbav:"enabled"`
	Reason    string    `dynamodbav:"reason"`
	From      string    `dynamodbav:"from,omitempty"`
	TopicARN  string    `dynamodbav:"topicArn,omitempty"`
	URL       string    `dynamodbav:"url,omitempty"`
	SecretSet bool      `dynamodbav:"secretSet"`
	Contacts  *Contacts `dynamodbav:"contacts,omitempty"`
	Subject   string    `dynamodbav:"subject,omitempty"`
	Body      string    `dynamodbav:"body,omitempty"`
}

type FixConfig struct {
	Job     string `dynamodbav:"job"`
	Enabled bool   `dynamodbav:"enabled"`
	Reason  string `dynamodbav:"reason"`
}

type RouteConfig struct {
	Mode         string   `dynamodbav:"mode"`
	URL          string   `dynamodbav:"url,omitempty"`
	ServerName   string   `dynamodbav:"serverName,omitempty"`
	ServerURL    string   `dynamodbav:"serverUrl,omitempty"`
	SecretArn    string   `dynamodbav:"secretArn,omitempty"`
	AllowedTools []string `dynamodbav:"allowedTools,omitempty"`
	Enabled      bool     `dynamodbav:"enabled"`
	Reason       string   `dynamodbav:"reason"`
	Tools        int      `dynamodbav:"tools"`
}

type Replay struct {
	Enabled       bool    `dynamodbav:"enabled" json:"enabled"`
	OrganicFactor float64 `dynamodbav:"organicFactor" json:"organicFactor"`
}

type ExecutorConfig struct {
	ProgramID   string
	Kind        string
	Replay      Replay
	Channels    map[string]Channel
	Approvers   []string
	ApproverIDs []string
	UpdatedAt   time.Time
	Fix         *FixConfig
	Route       *RouteConfig
}

type executorItem struct {
	PK          string             `dynamodbav:"pk"`
	SK          string             `dynamodbav:"sk"`
	Channels    map[string]Channel `dynamodbav:"channels"`
	Approvers   []string           `dynamodbav:"approvers"`
	ApproverIDs []string           `dynamodbav:"approverIds"`
	UpdatedAt   string             `dynamodbav:"updatedAt"`
	Replay      *Replay            `dynamodbav:"replay,omitempty"`
	Fix         *FixConfig         `dynamodbav:"fix,omitempty"`
	Route       *RouteConfig       `dynamodbav:"route,omitempty"`
}

type Executors struct {
	client DynamoAPI
	table  string
}

func NewExecutors(client DynamoAPI, table string) *Executors {
	return &Executors{client: client, table: table}
}

func ExecutorKey(kind string) string { return "EXECUTOR#" + kind }

func (s *Executors) PutExecutorConfig(ctx context.Context, c ExecutorConfig) error {
	av, err := attributevalue.MarshalMap(executorItem{
		PK: ProgramKey(c.ProgramID), SK: ExecutorKey(c.Kind), Channels: c.Channels, Approvers: c.Approvers,
		ApproverIDs: c.ApproverIDs, UpdatedAt: c.UpdatedAt.UTC().Format(time.RFC3339),
		Replay: storeReplay(c.Replay), Fix: c.Fix, Route: c.Route,
	})
	if err != nil {
		return fmt.Errorf("encode %s executor of %s: %w", c.Kind, c.ProgramID, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: av}); err != nil {
		return fmt.Errorf("put %s executor of %s: %w", c.Kind, c.ProgramID, err)
	}
	return nil
}

func (s *Executors) GetExecutorConfig(ctx context.Context, programID, kind string) (ExecutorConfig, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: ProgramKey(programID)}, "sk": &types.AttributeValueMemberS{Value: ExecutorKey(kind)},
		},
	})
	if err != nil {
		return ExecutorConfig{}, fmt.Errorf("get %s executor of %s: %w", kind, programID, err)
	}
	if len(out.Item) == 0 {
		return ExecutorConfig{}, fmt.Errorf("%s executor of %s: %w", kind, programID, ErrExecutorNotConnected)
	}
	var item executorItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return ExecutorConfig{}, fmt.Errorf("decode %s executor of %s: %w", kind, programID, err)
	}
	at, err := time.Parse(time.RFC3339, item.UpdatedAt)
	if err != nil {
		return ExecutorConfig{}, fmt.Errorf("decode %s executor of %s updatedAt: %w", kind, programID, err)
	}
	cfg := ExecutorConfig{
		ProgramID: programID, Kind: kind, Channels: item.Channels, Approvers: item.Approvers, ApproverIDs: item.ApproverIDs, UpdatedAt: at,
		Fix: item.Fix, Route: item.Route,
	}
	if item.Replay != nil {
		cfg.Replay = *item.Replay
	}
	return cfg, nil
}

func storeReplay(r Replay) *Replay {
	if !r.Enabled {
		return nil
	}
	return &r
}
