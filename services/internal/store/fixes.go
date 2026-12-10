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

const (
	FixStarting  = "starting"
	FixRunning   = "running"
	FixSucceeded = "succeeded"
	FixFailed    = "failed"
)

type FixAttempt struct {
	Program, Subject                      string
	Attempt                               int
	ActionID, RunID, Job, JobRunID, State string
	StartedAt                             time.Time
}

type fixItem struct {
	PK        string `dynamodbav:"pk"`
	SK        string `dynamodbav:"sk"`
	Program   string `dynamodbav:"program"`
	Subject   string `dynamodbav:"subject"`
	Attempt   int    `dynamodbav:"attempt"`
	ActionID  string `dynamodbav:"actionId"`
	RunID     string `dynamodbav:"runId"`
	Job       string `dynamodbav:"job"`
	JobRunID  string `dynamodbav:"jobRunId,omitempty"`
	State     string `dynamodbav:"state"`
	StartedAt string `dynamodbav:"startedAt"`
}

type Fixes struct {
	client DynamoAPI
	table  string
}

func NewFixes(client DynamoAPI, table string) *Fixes { return &Fixes{client: client, table: table} }

func FixKey(program, subject string) string { return "FIX#" + program + "#" + subject }

func AttemptKey(n int) string { return fmt.Sprintf("ATTEMPT#%02d", n) }

func fixAttemptKey(program, subject string, n int) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: FixKey(program, subject)},
		"sk": &types.AttributeValueMemberS{Value: AttemptKey(n)},
	}
}

func (s *Fixes) CreateAttempt(ctx context.Context, a FixAttempt) (FixAttempt, bool, error) {
	item, err := attributevalue.MarshalMap(fixItem{
		PK: FixKey(a.Program, a.Subject), SK: AttemptKey(a.Attempt), Program: a.Program, Subject: a.Subject,
		Attempt: a.Attempt, ActionID: a.ActionID, RunID: a.RunID, Job: a.Job, JobRunID: a.JobRunID, State: a.State,
		StartedAt: a.StartedAt.UTC().Format(time.RFC3339Nano),
	})
	if err != nil {
		return FixAttempt{}, false, fmt.Errorf("encode fix attempt %s: %w", a.ActionID, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)"),
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		existing, _, err := s.GetAttempt(ctx, a.Program, a.Subject, a.Attempt)
		return existing, false, err
	}
	if err != nil {
		return FixAttempt{}, false, fmt.Errorf("put fix attempt %s: %w", a.ActionID, err)
	}
	return a, true, nil
}

func (s *Fixes) GetAttempt(ctx context.Context, program, subject string, n int) (FixAttempt, bool, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table), Key: fixAttemptKey(program, subject, n), ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return FixAttempt{}, false, fmt.Errorf("get fix attempt %s: %w", FixKey(program, subject), err)
	}
	if len(out.Item) == 0 {
		return FixAttempt{}, false, nil
	}
	a, err := decodeFixAttempt(out.Item)
	return a, err == nil, err
}

func (s *Fixes) LatestAttempt(ctx context.Context, program, subject string) (FixAttempt, bool, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName: aws.String(s.table), KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: FixKey(program, subject)}},
		ScanIndexForward:          aws.Bool(false), Limit: aws.Int32(1), ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return FixAttempt{}, false, fmt.Errorf("query fix attempts %s: %w", FixKey(program, subject), err)
	}
	if len(out.Items) == 0 {
		return FixAttempt{}, false, nil
	}
	a, err := decodeFixAttempt(out.Items[0])
	return a, err == nil, err
}

func (s *Fixes) MoveAttempt(ctx context.Context, a FixAttempt, fromState, fromStartedAt string) (bool, error) {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: fixAttemptKey(a.Program, a.Subject, a.Attempt),
		UpdateExpression:         aws.String("SET #s = :to, jobRunId = :run, startedAt = :at, actionId = :action"),
		ConditionExpression:      aws.String("#s = :from AND startedAt = :was"),
		ExpressionAttributeNames: map[string]string{"#s": "state"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":to": &types.AttributeValueMemberS{Value: a.State}, ":run": &types.AttributeValueMemberS{Value: a.JobRunID},
			":at":     &types.AttributeValueMemberS{Value: a.StartedAt.UTC().Format(time.RFC3339Nano)},
			":action": &types.AttributeValueMemberS{Value: a.ActionID},
			":from":   &types.AttributeValueMemberS{Value: fromState}, ":was": &types.AttributeValueMemberS{Value: fromStartedAt},
		},
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("move fix attempt %s: %w", FixKey(a.Program, a.Subject), err)
	}
	return true, nil
}

func decodeFixAttempt(av map[string]types.AttributeValue) (FixAttempt, error) {
	var item fixItem
	if err := attributevalue.UnmarshalMap(av, &item); err != nil {
		return FixAttempt{}, fmt.Errorf("decode fix attempt: %w", err)
	}
	at, err := time.Parse(time.RFC3339Nano, item.StartedAt)
	if err != nil {
		return FixAttempt{}, fmt.Errorf("decode fix attempt %s: %w", item.PK, err)
	}
	return FixAttempt{
		Program: item.Program, Subject: item.Subject, Attempt: item.Attempt, ActionID: item.ActionID, RunID: item.RunID,
		Job: item.Job, JobRunID: item.JobRunID, State: item.State, StartedAt: at,
	}, nil
}

func FormatStartedAt(t time.Time) string { return t.UTC().Format(time.RFC3339Nano) }
