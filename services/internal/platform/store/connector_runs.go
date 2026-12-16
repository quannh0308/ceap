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

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

type ConnectorRuns struct {
	client AppAPI
	table  string
}

type connectorRunItem struct {
	PK        string     `dynamodbav:"pk"`
	SK        string     `dynamodbav:"sk"`
	AppID     string     `dynamodbav:"appId"`
	DatasetID string     `dynamodbav:"datasetId"`
	Status    string     `dynamodbav:"status"`
	Reason    string     `dynamodbav:"reason"`
	Version   int        `dynamodbav:"version"`
	Attempt   int        `dynamodbav:"attempt"`
	At        time.Time  `dynamodbav:"at"`
	StartedAt *time.Time `dynamodbav:"startedAt,omitempty"`
	EndedAt   *time.Time `dynamodbav:"endedAt,omitempty"`
}

func NewConnectorRuns(client AppAPI, table string) *ConnectorRuns {
	return &ConnectorRuns{client: client, table: table}
}

func ConnectorRunIndexKey(runID string) string { return "CONNECTORRUN#" + runID }

func (s *ConnectorRuns) buildKey(run *app.ConnectorRun) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: ConnectorKey(run.DatasetID)}, "sk": &types.AttributeValueMemberS{Value: "RUN#" + run.RunID},
	}
}

func (s *ConnectorRuns) PutQueuedRun(ctx context.Context, run app.ConnectorRun) error {
	item, err := attributevalue.MarshalMap(connectorRunItem{
		PK: ConnectorKey(run.DatasetID), SK: "RUN#" + run.RunID, AppID: run.AppID, DatasetID: run.DatasetID,
		Status: app.RunQueued, At: run.At.UTC(),
	})
	if err != nil {
		return fmt.Errorf("encode connector run %s: %w", run.RunID, err)
	}
	item["gsi1pk"] = &types.AttributeValueMemberS{Value: ConnectorRunIndexKey(run.RunID)}
	item["gsi1sk"] = &types.AttributeValueMemberS{Value: "RUN"}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("put connector run %s: %w", run.RunID, err)
	}
	return nil
}

func (s *ConnectorRuns) ClaimRun(ctx context.Context, run app.ConnectorRun, attempt int, now time.Time) error {
	at := now.UTC().Format(time.RFC3339Nano)
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.buildKey(&run),
		UpdateExpression: aws.String("SET #s = :running, startedAt = :at, attempt = :attempt, appId = :app, datasetId = :ds, " +
			"gsi1pk = :gpk, gsi1sk = :gsk, #a = if_not_exists(#a, :at), reason = :empty, version = if_not_exists(version, :zero)"),
		ConditionExpression:      aws.String("attribute_not_exists(pk) OR #s = :queued"),
		ExpressionAttributeNames: map[string]string{"#s": "status", "#a": "at"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":running": &types.AttributeValueMemberS{Value: app.RunRunning}, ":queued": &types.AttributeValueMemberS{Value: app.RunQueued},
			":at": &types.AttributeValueMemberS{Value: at}, ":attempt": &types.AttributeValueMemberN{Value: strconv.Itoa(attempt)},
			":app": &types.AttributeValueMemberS{Value: run.AppID}, ":ds": &types.AttributeValueMemberS{Value: run.DatasetID},
			":gpk": &types.AttributeValueMemberS{Value: ConnectorRunIndexKey(run.RunID)}, ":gsk": &types.AttributeValueMemberS{Value: "RUN"},
			":empty": &types.AttributeValueMemberS{Value: ""}, ":zero": &types.AttributeValueMemberN{Value: "0"},
		},
	})
	var claimed *types.ConditionalCheckFailedException
	if errors.As(err, &claimed) {
		return fmt.Errorf("claim connector run %s: %w", run.RunID, app.ErrRunClaimed)
	}
	if err != nil {
		return fmt.Errorf("claim connector run %s: %w", run.RunID, err)
	}
	return nil
}

func (s *ConnectorRuns) FinishRun(ctx context.Context, run app.ConnectorRun, now time.Time) error {
	return s.endRun(ctx, run, now, "#s IN (:running, :queued)")
}

func (s *ConnectorRuns) FailRun(ctx context.Context, run app.ConnectorRun, now time.Time) error {
	return s.endRun(ctx, run, now, "attribute_not_exists(pk) OR #s IN (:running, :queued)")
}

func (s *ConnectorRuns) endRun(ctx context.Context, run app.ConnectorRun, now time.Time, condition string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.buildKey(&run),
		UpdateExpression: aws.String("SET #s = :status, reason = :reason, version = :version, endedAt = :at, appId = :app, datasetId = :ds, " +
			"gsi1pk = :gpk, gsi1sk = :gsk, #a = if_not_exists(#a, :at)"),
		ConditionExpression:      aws.String(condition),
		ExpressionAttributeNames: map[string]string{"#s": "status", "#a": "at"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":status": &types.AttributeValueMemberS{Value: run.Status}, ":reason": &types.AttributeValueMemberS{Value: run.Reason},
			":version": &types.AttributeValueMemberN{Value: strconv.Itoa(run.Version)}, ":at": &types.AttributeValueMemberS{Value: now.UTC().Format(time.RFC3339Nano)},
			":app": &types.AttributeValueMemberS{Value: run.AppID}, ":ds": &types.AttributeValueMemberS{Value: run.DatasetID},
			":gpk": &types.AttributeValueMemberS{Value: ConnectorRunIndexKey(run.RunID)}, ":gsk": &types.AttributeValueMemberS{Value: "RUN"},
			":running": &types.AttributeValueMemberS{Value: app.RunRunning}, ":queued": &types.AttributeValueMemberS{Value: app.RunQueued},
		},
	})
	var moved *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &moved) {
		return fmt.Errorf("end connector run %s: %w", run.RunID, err)
	}
	return nil
}

func (s *ConnectorRuns) GetRun(ctx context.Context, runID string) (app.RunRecord, error) {
	items, err := queryIndex(ctx, s.client, s.table, ConnectorRunIndexKey(runID))
	if err != nil {
		return app.RunRecord{}, fmt.Errorf("get connector run %s: %w", runID, err)
	}
	if len(items) == 0 {
		return app.RunRecord{}, fmt.Errorf("connector run %s: %w", runID, app.ErrRunNotFound)
	}
	var item connectorRunItem
	if err := attributevalue.UnmarshalMap(items[0], &item); err != nil {
		return app.RunRecord{}, fmt.Errorf("decode connector run %s: %w", runID, err)
	}
	return app.RunRecord{
		ConnectorRun: app.ConnectorRun{
			RunID: runID, AppID: item.AppID, DatasetID: item.DatasetID, Version: item.Version,
			Status: item.Status, Reason: item.Reason, At: item.At,
		},
		StartedAt: item.StartedAt, EndedAt: item.EndedAt,
	}, nil
}
