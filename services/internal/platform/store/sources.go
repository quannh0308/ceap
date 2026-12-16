package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

// Sources keeps source records and the import record of each imported dataset version.
type Sources struct {
	client DynamoAPI
	table  string
}

type sourceItem struct {
	PK     string `dynamodbav:"pk"`
	SK     string `dynamodbav:"sk"`
	Source string `dynamodbav:"source"`
	Check  string `dynamodbav:"check,omitempty"`
}

type importItem struct {
	PK         string    `dynamodbav:"pk"`
	SK         string    `dynamodbav:"sk"`
	Source     string    `dynamodbav:"source"`
	Estimate   string    `dynamodbav:"estimate,omitempty"`
	StartedBy  string    `dynamodbav:"startedBy,omitempty"`
	FailedKeys []string  `dynamodbav:"failedKeys,omitempty"`
	CreatedAt  time.Time `dynamodbav:"createdAt"`
}

func NewSources(client DynamoAPI, table string) *Sources {
	return &Sources{client: client, table: table}
}

func SourceKey(id string) string { return "SOURCE#" + id }

func ImportKey(version int) string { return fmt.Sprintf("IMPORT#%06d", version) }

func (s *Sources) key(pk, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}
}

func (s *Sources) PutSource(ctx context.Context, src source.Source) error {
	src.Check = nil
	body, err := json.Marshal(src)
	if err != nil {
		return fmt.Errorf("encode source %s: %w", src.ID, err)
	}
	item, err := attributevalue.MarshalMap(sourceItem{PK: SourceKey(src.ID), SK: "META", Source: string(body)})
	if err != nil {
		return fmt.Errorf("encode source %s: %w", src.ID, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var taken *types.ConditionalCheckFailedException
	if errors.As(err, &taken) {
		return fmt.Errorf("put source %s: %w", src.ID, source.ErrTaken)
	}
	if err != nil {
		return fmt.Errorf("put source %s: %w", src.ID, err)
	}
	return nil
}

func (s *Sources) GetSource(ctx context.Context, id string) (source.Source, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: s.key(SourceKey(id), "META"), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return source.Source{}, fmt.Errorf("get source %s: %w", id, err)
	}
	if out.Item == nil {
		return source.Source{}, fmt.Errorf("%s: %w", id, source.ErrNotFound)
	}
	var item sourceItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return source.Source{}, fmt.Errorf("decode source %s: %w", id, err)
	}
	var src source.Source
	if err := json.Unmarshal([]byte(item.Source), &src); err != nil {
		return source.Source{}, fmt.Errorf("decode source %s: %w", id, err)
	}
	if item.Check == "" {
		return src, nil
	}
	var c source.Check
	if err := json.Unmarshal([]byte(item.Check), &c); err != nil {
		return source.Source{}, fmt.Errorf("decode the check of source %s: %w", id, err)
	}
	src.Check = &c
	return src, nil
}

func (s *Sources) PutCheck(ctx context.Context, id string, c source.Check) error {
	body, err := json.Marshal(c)
	if err != nil {
		return fmt.Errorf("encode the check of source %s: %w", id, err)
	}
	_, err = s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.key(SourceKey(id), "META"), UpdateExpression: aws.String("SET #c = :c"),
		ConditionExpression: aws.String("attribute_exists(pk)"), ExpressionAttributeNames: map[string]string{"#c": "check"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":c": &types.AttributeValueMemberS{Value: string(body)}},
	})
	if err != nil {
		return fmt.Errorf("put the check of source %s: %w", id, err)
	}
	return nil
}

func (s *Sources) PutImport(ctx context.Context, im source.Import) error {
	item, err := attributevalue.MarshalMap(importItem{PK: DatasetKey(im.Dataset), SK: ImportKey(im.Version), Source: im.Source, CreatedAt: im.CreatedAt.UTC()})
	if err != nil {
		return fmt.Errorf("encode the import of %s version %d: %w", im.Dataset, im.Version, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("put the import of %s version %d: %w", im.Dataset, im.Version, err)
	}
	return nil
}

func (s *Sources) GetImport(ctx context.Context, datasetID string, version int) (source.Import, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: s.key(DatasetKey(datasetID), ImportKey(version)), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return source.Import{}, fmt.Errorf("get the import of %s version %d: %w", datasetID, version, err)
	}
	if out.Item == nil {
		return source.Import{}, fmt.Errorf("import of %s version %d: %w", datasetID, version, source.ErrNotFound)
	}
	var item importItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return source.Import{}, fmt.Errorf("decode the import of %s version %d: %w", datasetID, version, err)
	}
	im := source.Import{Dataset: datasetID, Version: version, Source: item.Source, StartedBy: item.StartedBy, FailedKeys: item.FailedKeys, CreatedAt: item.CreatedAt}
	if item.Estimate == "" {
		return im, nil
	}
	var e source.Estimate
	if err := json.Unmarshal([]byte(item.Estimate), &e); err != nil {
		return source.Import{}, fmt.Errorf("decode the estimate of %s version %d: %w", datasetID, version, err)
	}
	im.Estimate = &e
	return im, nil
}

func (s *Sources) MarkImportStarted(ctx context.Context, datasetID string, version int, by, estimateID string) error {
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.key(DatasetKey(datasetID), ImportKey(version)),
		UpdateExpression:    aws.String("SET startedBy = :by"),
		ConditionExpression: aws.String("attribute_exists(pk) AND contains(estimate, :e)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":by": &types.AttributeValueMemberS{Value: by}, ":e": &types.AttributeValueMemberS{Value: `"id":"` + estimateID + `"`},
		},
	})
	var stale *types.ConditionalCheckFailedException
	if errors.As(err, &stale) {
		return &source.FieldError{Field: "estimateId", Reason: source.ErrStaleEstimate.Error()}
	}
	if err != nil {
		return fmt.Errorf("mark the import of %s version %d started: %w", datasetID, version, err)
	}
	return nil
}
