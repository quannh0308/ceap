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

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

func (s *Datasets) GetDatasetVersion(ctx context.Context, id string, version int) (dataset.Dataset, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName:      aws.String(s.table),
		Key:            buildItemKey(id, version),
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return dataset.Dataset{}, fmt.Errorf("get dataset %s version %d: %w", id, version, err)
	}
	if len(out.Item) == 0 {
		return dataset.Dataset{}, fmt.Errorf("dataset %s version %d: %w", id, version, dataset.ErrNotFound)
	}
	var item datasetItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return dataset.Dataset{}, fmt.Errorf("decode dataset %s: %w", id, err)
	}
	return convertItem(id, item)
}

func (s *Datasets) PutSchema(ctx context.Context, id string, version int, schema dataset.Schema) error {
	block, err := attributevalue.Marshal(buildSchemaItem(schema))
	if err != nil {
		return fmt.Errorf("encode schema %s: %w", id, err)
	}
	values := map[string]types.AttributeValue{
		":ss":    &types.AttributeValueMemberS{Value: string(schema.Status)},
		":sc":    block,
		":ready": &types.AttributeValueMemberS{Value: string(dataset.StatusReady)},
	}
	update := "SET schemaStatus = :ss, #schema = :sc REMOVE confirmedBy, confirmedAt"
	if schema.Status == dataset.SchemaConfirmed {
		update = "SET schemaStatus = :ss, #schema = :sc, confirmedBy = :by, confirmedAt = :at"
		values[":by"] = &types.AttributeValueMemberS{Value: schema.ConfirmedBy}
		values[":at"] = &types.AttributeValueMemberS{Value: schema.ConfirmedAt.UTC().Format(time.RFC3339)}
	}
	_, err = s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName:                           aws.String(s.table),
		Key:                                 buildItemKey(id, version),
		UpdateExpression:                    aws.String(update),
		ConditionExpression:                 aws.String("#s = :ready"),
		ExpressionAttributeNames:            map[string]string{"#s": "status", "#schema": "schema"},
		ExpressionAttributeValues:           values,
		ReturnValuesOnConditionCheckFailure: types.ReturnValuesOnConditionCheckFailureAllOld,
	})
	var conflict *types.ConditionalCheckFailedException
	if errors.As(err, &conflict) {
		return &dataset.StatusError{ID: id, Version: version, Status: readStatus(conflict.Item), Err: dataset.ErrNotReady}
	}
	if err != nil {
		return fmt.Errorf("put schema %s version %d: %w", id, version, err)
	}
	return nil
}

func buildItemKey(id string, version int) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: DatasetKey(id)},
		"sk": &types.AttributeValueMemberS{Value: VersionKey(version)},
	}
}

func readStatus(item map[string]types.AttributeValue) dataset.Status {
	if s, ok := item["status"].(*types.AttributeValueMemberS); ok {
		return dataset.Status(s.Value)
	}
	return ""
}

func buildSchemaItem(s dataset.Schema) schemaItem {
	return schemaItem{
		Source: s.Source, EntityKey: s.EntityKey, TimeColumn: s.TimeColumn, PIIColumns: s.PIIColumns, Personal: buildPersonalItems(s.Personal),
		Meanings: s.Meanings, Reasons: s.Reasons, SuggestedKey: s.SuggestedKey,
		Summary: s.Summary, About: s.About, GoodFor: s.GoodFor, RowNoun: s.RowNoun,
	}
}

func convertSchema(item datasetItem) (dataset.Schema, error) {
	s := dataset.Schema{Status: dataset.SchemaStatus(item.SchemaStatus), ConfirmedBy: item.ConfirmedBy}
	if s.Status == "" {
		s.Status = dataset.SchemaNone
	}
	if b := item.Schema; b != nil {
		s.Source, s.EntityKey, s.TimeColumn, s.PIIColumns = b.Source, b.EntityKey, b.TimeColumn, b.PIIColumns
		s.Personal = convertPersonalItems(b.Personal)
		s.Meanings, s.Reasons, s.SuggestedKey = b.Meanings, b.Reasons, b.SuggestedKey
		s.Summary, s.About, s.GoodFor, s.RowNoun = b.Summary, b.About, b.GoodFor, b.RowNoun
	}
	if item.ConfirmedAt == "" {
		return s, nil
	}
	at, err := time.Parse(time.RFC3339, item.ConfirmedAt)
	if err != nil {
		return dataset.Schema{}, fmt.Errorf("decode confirmedAt: %w", err)
	}
	s.ConfirmedAt = at
	return s, nil
}

type personalItem struct {
	Column     string `dynamodbav:"column"`
	Kind       string `dynamodbav:"kind"`
	Reason     string `dynamodbav:"reason"`
	Normaliser string `dynamodbav:"normaliser"`
}

func buildPersonalItems(found []personal.Finding) []personalItem {
	items := make([]personalItem, len(found))
	for i, f := range found {
		items[i] = personalItem(f)
	}
	return items
}

func convertPersonalItems(items []personalItem) []personal.Finding {
	if len(items) == 0 {
		return nil
	}
	found := make([]personal.Finding, len(items))
	for i, it := range items {
		found[i] = personal.Finding(it)
	}
	return found
}
