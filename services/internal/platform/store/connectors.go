package store

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const connectorLock = "LOCK"

type Connectors struct {
	client AppAPI
	table  string
}

type connectorItem struct {
	PK           string            `dynamodbav:"pk"`
	SK           string            `dynamodbav:"sk"`
	GSI1PK       string            `dynamodbav:"gsi1pk"`
	GSI1SK       string            `dynamodbav:"gsi1sk"`
	AppID        string            `dynamodbav:"appId"`
	Name         string            `dynamodbav:"name"`
	Schedule     string            `dynamodbav:"schedule"`
	ScheduleName string            `dynamodbav:"scheduleName"`
	Runtime      string            `dynamodbav:"targetRuntime"`
	Target       string            `dynamodbav:"targetName"`
	Config       map[string]string `dynamodbav:"config"`
	EnabledBy    string            `dynamodbav:"enabledBy"`
	EnabledAt    time.Time         `dynamodbav:"enabledAt"`
	LastRunID    string            `dynamodbav:"lastRunId,omitempty"`
	LastStatus   string            `dynamodbav:"lastStatus,omitempty"`
	LastReason   string            `dynamodbav:"lastReason,omitempty"`
	LastVersion  int               `dynamodbav:"lastVersion,omitempty"`
	LastRunAt    *time.Time        `dynamodbav:"lastRunAt,omitempty"`
}

func NewConnectors(client AppAPI, table string) *Connectors {
	return &Connectors{client: client, table: table}
}

func ConnectorKey(datasetID string) string { return "CONNECTOR#" + datasetID }

func AppConnectorsKey(appID string) string { return AppKey(appID) + "#CONNECTORS" }

func (s *Connectors) buildKey(datasetID, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: ConnectorKey(datasetID)}, "sk": &types.AttributeValueMemberS{Value: sk},
	}
}

func (s *Connectors) PutConnector(ctx context.Context, link app.ConnectorLink) error {
	item, err := attributevalue.MarshalMap(connectorItem{
		PK: ConnectorKey(link.DatasetID), SK: AppKey(link.AppID), GSI1PK: AppConnectorsKey(link.AppID), GSI1SK: ConnectorKey(link.DatasetID),
		AppID: link.AppID, Name: link.Name,
		Schedule: link.Schedule, ScheduleName: link.ScheduleName, Runtime: link.Target.Runtime, Target: link.Target.Name,
		Config: link.Config, EnabledBy: link.EnabledBy, EnabledAt: link.EnabledAt.UTC(),
	})
	if err != nil {
		return fmt.Errorf("encode connector %s for %s: %w", link.AppID, link.DatasetID, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("put connector %s for %s: %w", link.AppID, link.DatasetID, err)
	}
	return nil
}

func (s *Connectors) GetConnector(ctx context.Context, datasetID, appID string) (app.ConnectorLink, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: s.buildKey(datasetID, AppKey(appID)), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return app.ConnectorLink{}, fmt.Errorf("get connector %s for %s: %w", appID, datasetID, err)
	}
	if len(out.Item) == 0 {
		return app.ConnectorLink{}, fmt.Errorf("connector %s for %s: %w", appID, datasetID, app.ErrConnectorNotEnabled)
	}
	return decodeConnector(datasetID, out.Item)
}

func (s *Connectors) ListConnectors(ctx context.Context, datasetID string) ([]app.ConnectorLink, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :app)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: ConnectorKey(datasetID)}, ":app": &types.AttributeValueMemberS{Value: AppKey("")},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("list connectors for %s: %w", datasetID, err)
	}
	links := []app.ConnectorLink{}
	for _, item := range out.Items {
		if sk, ok := item["sk"].(*types.AttributeValueMemberS); ok && sk.Value == connectorLock {
			continue
		}
		link, err := decodeConnector(datasetID, item)
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, nil
}

func (s *Connectors) ListAppConnectors(ctx context.Context, appID string) ([]app.ConnectorLink, error) {
	items, err := queryIndex(ctx, s.client, s.table, AppConnectorsKey(appID))
	if err != nil {
		return nil, fmt.Errorf("list connectors of %s: %w", appID, err)
	}
	links := make([]app.ConnectorLink, 0, len(items))
	for _, item := range items {
		pk, _ := item["pk"].(*types.AttributeValueMemberS)
		if pk == nil {
			continue
		}
		link, err := decodeConnector(strings.TrimPrefix(pk.Value, "CONNECTOR#"), item)
		if err != nil {
			return nil, err
		}
		links = append(links, link)
	}
	return links, nil
}

func decodeConnector(datasetID string, raw map[string]types.AttributeValue) (app.ConnectorLink, error) {
	var item connectorItem
	if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
		return app.ConnectorLink{}, fmt.Errorf("decode connector for %s: %w", datasetID, err)
	}
	link := app.ConnectorLink{
		DatasetID: datasetID, AppID: item.AppID, Name: item.Name, Schedule: item.Schedule, ScheduleName: item.ScheduleName,
		Target: app.Target{Runtime: item.Runtime, Name: item.Target}, Config: item.Config, EnabledBy: item.EnabledBy, EnabledAt: item.EnabledAt,
	}
	if item.LastRunID != "" && item.LastRunAt != nil {
		link.Last = &app.ConnectorRun{
			RunID: item.LastRunID, DatasetID: datasetID, AppID: item.AppID, Version: item.LastVersion,
			Status: item.LastStatus, Reason: item.LastReason, At: *item.LastRunAt,
		}
	}
	return link, nil
}

func (s *Connectors) DeleteConnector(ctx context.Context, datasetID, appID string) error {
	if _, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: s.buildKey(datasetID, AppKey(appID))}); err != nil {
		return fmt.Errorf("delete connector %s for %s: %w", appID, datasetID, err)
	}
	return nil
}

func (s *Connectors) TakeConnectorLock(ctx context.Context, datasetID, runID string, now time.Time) error {
	item := s.buildKey(datasetID, connectorLock)
	item["runId"] = &types.AttributeValueMemberS{Value: runID}
	item["expiresAt"] = &types.AttributeValueMemberN{Value: strconv.FormatInt(now.Add(app.ConnectorLockTTL).Unix(), 10)}
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: item,
		ConditionExpression:       aws.String("attribute_not_exists(sk) OR expiresAt <= :now"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":now": &types.AttributeValueMemberN{Value: strconv.FormatInt(now.Unix(), 10)}},
	})
	var held *types.ConditionalCheckFailedException
	if errors.As(err, &held) {
		return fmt.Errorf("lock %s: %w", datasetID, app.ErrConnectorBusy)
	}
	if err != nil {
		return fmt.Errorf("lock %s: %w", datasetID, err)
	}
	return nil
}

func (s *Connectors) ReleaseConnectorLock(ctx context.Context, datasetID, runID string) error {
	_, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String(s.table), Key: s.buildKey(datasetID, connectorLock),
		ConditionExpression:       aws.String("runId = :run"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":run": &types.AttributeValueMemberS{Value: runID}},
	})
	var gone *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &gone) {
		return fmt.Errorf("release lock %s: %w", datasetID, err)
	}
	return nil
}

func (s *Connectors) RecordConnectorRun(ctx context.Context, run app.ConnectorRun) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.buildKey(run.DatasetID, AppKey(run.AppID)),
		UpdateExpression:    aws.String("SET lastRunId = :id, lastStatus = :status, lastReason = :reason, lastVersion = :version, lastRunAt = :at"),
		ConditionExpression: aws.String("attribute_exists(pk)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":id": &types.AttributeValueMemberS{Value: run.RunID}, ":status": &types.AttributeValueMemberS{Value: run.Status},
			":reason": &types.AttributeValueMemberS{Value: run.Reason}, ":version": &types.AttributeValueMemberN{Value: strconv.Itoa(run.Version)},
			":at": &types.AttributeValueMemberS{Value: run.At.UTC().Format(time.RFC3339Nano)},
		},
	})
	var gone *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &gone) {
		return fmt.Errorf("record connector run %s: %w", run.RunID, err)
	}
	return nil
}

func (s *Datasets) FailPendingVersion(ctx context.Context, id string, version int, reason string, now time.Time) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: buildItemKey(id, version),
		UpdateExpression:         aws.String("SET #s = :failed, reason = :reason, updatedAt = :at"),
		ConditionExpression:      aws.String("#s = :pending"),
		ExpressionAttributeNames: map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":failed": &types.AttributeValueMemberS{Value: string(dataset.StatusFailed)}, ":pending": &types.AttributeValueMemberS{Value: string(dataset.StatusPendingUpload)},
			":reason": &types.AttributeValueMemberS{Value: strings.TrimSpace(reason)}, ":at": &types.AttributeValueMemberS{Value: now.UTC().Format(time.RFC3339)},
		},
	})
	var moved *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &moved) {
		return fmt.Errorf("fail dataset %s version %d: %w", id, version, err)
	}
	return nil
}
