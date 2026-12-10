package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/chooser"
)

const (
	StatusExecuted = "executed"
	StatusAllowed  = "allowed"
	StatusDeferred = "deferred"
	StatusSending  = "sending"
	StatusFailed   = "failed"
)

type Action struct {
	RunID, ActionID, ProgramID, GapID, Subject, Field, Kind, Status string
	Value, Source, ApprovedBy, PersonKey, Reason, Channel           string
	ProgramVersion, Attempts                                        int
	Confidence, PSuccess, Cost, EV                                  float64
	Considered                                                      []chooser.Option
	ExecutedAt                                                      time.Time
}

type actionItem struct {
	PK             string           `dynamodbav:"pk"`
	SK             string           `dynamodbav:"sk"`
	ProgramID      string           `dynamodbav:"programId"`
	ProgramVersion int              `dynamodbav:"programVersion"`
	GapID          string           `dynamodbav:"gapId"`
	Subject        string           `dynamodbav:"subject"`
	Field          string           `dynamodbav:"field"`
	Kind           string           `dynamodbav:"kind"`
	Status         string           `dynamodbav:"status"`
	Value          string           `dynamodbav:"value"`
	Confidence     float64          `dynamodbav:"confidence"`
	Source         string           `dynamodbav:"source"`
	ApprovedBy     string           `dynamodbav:"approvedBy"`
	ExecutedAt     string           `dynamodbav:"executedAt,omitempty"`
	PSuccess       float64          `dynamodbav:"pSuccess,omitempty"`
	Cost           float64          `dynamodbav:"cost,omitempty"`
	EV             float64          `dynamodbav:"ev,omitempty"`
	Considered     []chooser.Option `dynamodbav:"considered,omitempty"`
	PersonKey      string           `dynamodbav:"personKey,omitempty"`
	Reason         string           `dynamodbav:"budgetKeyFull,omitempty"`
	Channel        string           `dynamodbav:"channel,omitempty"`
	Attempts       int              `dynamodbav:"attempts,omitempty"`
}

type Actions struct {
	client DynamoAPI
	table  string
}

func NewActions(client DynamoAPI, table string) *Actions {
	return &Actions{client: client, table: table}
}

func ActionKey(actionID string) string { return "ACTION#" + actionID }

func MarshalAction(a *Action) (map[string]types.AttributeValue, error) {
	item := actionItem{
		PK: RunKey(a.RunID), SK: ActionKey(a.ActionID), ProgramID: a.ProgramID, ProgramVersion: a.ProgramVersion,
		GapID: a.GapID, Subject: a.Subject, Field: a.Field, Kind: a.Kind, Status: a.Status, Value: a.Value,
		Confidence: a.Confidence, Source: a.Source, ApprovedBy: a.ApprovedBy, PSuccess: a.PSuccess, Cost: a.Cost, EV: a.EV,
		Considered: a.Considered, PersonKey: a.PersonKey, Reason: a.Reason, Channel: a.Channel, Attempts: a.Attempts,
	}
	if !a.ExecutedAt.IsZero() {
		item.ExecutedAt = a.ExecutedAt.UTC().Format(time.RFC3339)
	}
	av, err := attributevalue.MarshalMap(item)
	if err != nil {
		return nil, fmt.Errorf("encode action %s: %w", a.ActionID, err)
	}
	return av, nil
}

func UnmarshalAction(raw map[string]types.AttributeValue) (Action, error) {
	var item actionItem
	if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
		return Action{}, fmt.Errorf("decode action: %w", err)
	}
	a := Action{
		RunID: strings.TrimPrefix(item.PK, "RUN#"), ActionID: strings.TrimPrefix(item.SK, "ACTION#"), ProgramID: item.ProgramID,
		GapID: item.GapID, Subject: item.Subject, Field: item.Field, Kind: item.Kind, Status: item.Status, Value: item.Value,
		Source: item.Source, ApprovedBy: item.ApprovedBy, PersonKey: item.PersonKey, Reason: item.Reason, Channel: item.Channel,
		ProgramVersion: item.ProgramVersion, Attempts: item.Attempts, Confidence: item.Confidence, PSuccess: item.PSuccess,
		Cost: item.Cost, EV: item.EV, Considered: item.Considered,
	}
	at, err := parseOptionalTime(item.ExecutedAt)
	if err != nil {
		return Action{}, fmt.Errorf("decode action %s executedAt: %w", a.ActionID, err)
	}
	a.ExecutedAt = at
	return a, nil
}

func (s *Actions) PutActions(ctx context.Context, items []Action) (int, error) {
	written := 0
	for i := range items {
		a := &items[i]
		av, err := MarshalAction(a)
		if err != nil {
			return written, err
		}
		_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
			TableName: aws.String(s.table), Item: av, ConditionExpression: aws.String("attribute_not_exists(sk)"),
		})
		var exists *types.ConditionalCheckFailedException
		if errors.As(err, &exists) {
			continue
		}
		if err != nil {
			return written, fmt.Errorf("put action %s of run %s: %w", a.ActionID, a.RunID, err)
		}
		written++
	}
	return written, nil
}
