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

	"github.com/quannh0308/ceap/services/internal/act/chooser"
)

const (
	StatusExecuted = "executed"
	StatusAllowed  = "allowed"
	StatusDeferred = "deferred"
	StatusSending  = "sending"
	StatusFailed   = "failed"
	ResultSuffix   = "#RESULT"
)

type Action struct {
	RunID, ActionID, ProgramID, GapID, Subject, Field, Kind, Status string
	Value, Source, ApprovedBy, PersonKey, Reason, Channel, Arm      string
	ProgramVersion, Attempts                                        int
	Confidence, PSuccess, Cost, EV                                  float64
	Considered                                                      []chooser.Option
	ExecutedAt                                                      time.Time
	RateLimited                                                     bool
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
	Reason         string           `dynamodbav:"reason,omitempty"`
	Channel        string           `dynamodbav:"channel,omitempty"`
	RateLimited    bool             `dynamodbav:"rateLimited,omitempty"`
	Attempts       int              `dynamodbav:"attempts,omitempty"`
	Arm            string           `dynamodbav:"arm,omitempty"`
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
		Considered: a.Considered, PersonKey: a.PersonKey, Reason: a.Reason, Channel: a.Channel, RateLimited: a.RateLimited, Attempts: a.Attempts, Arm: a.Arm,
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
		Source: item.Source, ApprovedBy: item.ApprovedBy, PersonKey: item.PersonKey, Reason: item.Reason, Channel: item.Channel, RateLimited: item.RateLimited, Arm: item.Arm,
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

var ErrActionNotFound = errors.New("action not found")

func (s *Actions) actionKey(runID, actionID string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: RunKey(runID)}, "sk": &types.AttributeValueMemberS{Value: ActionKey(actionID)},
	}
}

func (s *Actions) GetAction(ctx context.Context, runID, actionID string) (Action, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: s.actionKey(runID, actionID), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return Action{}, fmt.Errorf("get action %s of run %s: %w", actionID, runID, err)
	}
	if len(out.Item) == 0 {
		return Action{}, fmt.Errorf("action %s of run %s: %w", actionID, runID, ErrActionNotFound)
	}
	return UnmarshalAction(out.Item)
}

type batchIDsKey struct{}

func WithActionIDs(ctx context.Context, ids []string) context.Context {
	return context.WithValue(ctx, batchIDsKey{}, ids)
}

func ActionIDsFrom(ctx context.Context) ([]string, bool) {
	ids, ok := ctx.Value(batchIDsKey{}).([]string)
	return ids, ok
}

func (s *Actions) ListRunActions(ctx context.Context, runID string) ([]Action, error) {
	if ids, ok := ActionIDsFrom(ctx); ok {
		return s.getActions(ctx, runID, ids)
	}
	in := &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :action)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: RunKey(runID)}, ":action": &types.AttributeValueMemberS{Value: "ACTION#"},
		},
		ConsistentRead: aws.Bool(true),
	}
	var actions []Action
	for {
		out, err := s.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list actions of run %s: %w", runID, err)
		}
		for _, item := range out.Items {
			if sk, ok := item["sk"].(*types.AttributeValueMemberS); ok && strings.HasSuffix(sk.Value, ResultSuffix) {
				continue
			}
			a, err := UnmarshalAction(item)
			if err != nil {
				return nil, err
			}
			actions = append(actions, a)
		}
		if len(out.LastEvaluatedKey) == 0 {
			return actions, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func (s *Actions) getActions(ctx context.Context, runID string, ids []string) ([]Action, error) {
	actions := make([]Action, 0, len(ids))
	for _, id := range ids {
		a, err := s.GetAction(ctx, runID, id)
		if errors.Is(err, ErrActionNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		actions = append(actions, a)
	}
	return actions, nil
}

type ActionCounts struct {
	Allowed, Deferred, Executed, Failed, Answered, RateLimited int
	Receipts                                                   ReceiptCounts
}

type ReceiptCounts struct {
	Sent, Skipped, Failed int
}

func (c *ActionCounts) add(sk, status string) {
	if strings.HasSuffix(sk, ResultSuffix) {
		c.Answered++
		return
	}
	switch status {
	case StatusAllowed, StatusSending:
		c.Allowed++
	case StatusDeferred:
		c.Deferred++
	case StatusExecuted:
		c.Executed++
	case StatusFailed:
		c.Failed++
	}
}

func (s *Actions) CountRunActions(ctx context.Context, runID string) (ActionCounts, error) {
	in := &dynamodb.QueryInput{
		TableName:                aws.String(s.table),
		KeyConditionExpression:   aws.String("pk = :pk AND begins_with(sk, :action)"),
		ProjectionExpression:     aws.String("sk, #s, rateLimited, #k, answer"),
		ExpressionAttributeNames: map[string]string{"#s": "status", "#k": "kind"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: RunKey(runID)}, ":action": &types.AttributeValueMemberS{Value: "ACTION#"},
		},
	}
	var c ActionCounts
	for {
		out, err := s.client.Query(ctx, in)
		if err != nil {
			return c, fmt.Errorf("count actions of run %s: %w", runID, err)
		}
		for _, item := range out.Items {
			sk, _ := item["sk"].(*types.AttributeValueMemberS)
			status, _ := item["status"].(*types.AttributeValueMemberS)
			if limited, ok := item["rateLimited"].(*types.AttributeValueMemberBOOL); ok && limited.Value {
				c.RateLimited++
			}
			if sk != nil {
				c.add(sk.Value, readValue(status))
			}
			c.Receipts.add(item)
		}
		if len(out.LastEvaluatedKey) == 0 {
			return c, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func (r *ReceiptCounts) add(item map[string]types.AttributeValue) {
	kind, _ := item["kind"].(*types.AttributeValueMemberS)
	if readValue(kind) != "receipt" {
		return
	}
	answer, _ := item["answer"].(*types.AttributeValueMemberS)
	switch readValue(answer) {
	case "sent":
		r.Sent++
	case "skipped":
		r.Skipped++
	case "failed":
		r.Failed++
	}
}

func readValue(v *types.AttributeValueMemberS) string {
	if v == nil {
		return ""
	}
	return v.Value
}

func (s *Actions) MoveAction(ctx context.Context, a *Action, from string) (bool, error) {
	update := "SET #s = :to, attempts = :n"
	values := map[string]types.AttributeValue{
		":to": &types.AttributeValueMemberS{Value: a.Status}, ":from": &types.AttributeValueMemberS{Value: from},
		":n": &types.AttributeValueMemberN{Value: fmt.Sprint(a.Attempts)},
	}
	if !a.ExecutedAt.IsZero() {
		update += ", executedAt = :at"
		values[":at"] = &types.AttributeValueMemberS{Value: a.ExecutedAt.UTC().Format(time.RFC3339)}
	}
	if a.RateLimited {
		update += ", rateLimited = :rl"
		values[":rl"] = &types.AttributeValueMemberBOOL{Value: true}
	}
	if a.Reason != "" {
		update += ", reason = :r"
		values[":r"] = &types.AttributeValueMemberS{Value: a.Reason}
	}
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.actionKey(a.RunID, a.ActionID), UpdateExpression: aws.String(update),
		ConditionExpression: aws.String("#s = :from"), ExpressionAttributeNames: map[string]string{"#s": "status"}, ExpressionAttributeValues: values,
	})
	var moved *types.ConditionalCheckFailedException
	if errors.As(err, &moved) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("move action %s from %s to %s: %w", a.ActionID, from, a.Status, err)
	}
	return true, nil
}
