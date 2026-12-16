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

	"github.com/quannh0308/ceap/services/internal/act/program"
)

type Programs struct {
	client DynamoAPI
	table  string
}

type programItem struct {
	PK        string `dynamodbav:"pk"`
	SK        string `dynamodbav:"sk"`
	GSI1PK    string `dynamodbav:"gsi1pk,omitempty"`
	GSI1SK    string `dynamodbav:"gsi1sk,omitempty"`
	Hash      string `dynamodbav:"hash"`
	SpecYAML  string `dynamodbav:"specYaml"`
	GapsSQL   string `dynamodbav:"gapsSql"`
	DatasetID string `dynamodbav:"datasetId"`
	CreatedBy string `dynamodbav:"createdBy"`
	CreatedAt string `dynamodbav:"createdAt"`
}

func NewPrograms(client DynamoAPI, table string) *Programs {
	return &Programs{client: client, table: table}
}

func ProgramKey(id string) string { return "PROGRAM#" + id }

func (s *Programs) PutProgramVersion(ctx context.Context, v program.Version) error {
	av, err := attributevalue.MarshalMap(programItem{
		PK: ProgramKey(v.ID), SK: VersionKey(v.Version), GSI1PK: ProgramCatalogKey, GSI1SK: catalogSortKey(v.ID, v.Version),
		Hash: v.Hash, SpecYAML: v.SpecYAML, GapsSQL: v.GapsSQL,
		DatasetID: v.DatasetID, CreatedBy: v.CreatedBy, CreatedAt: v.CreatedAt.UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("encode program %s: %w", v.ID, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName:           aws.String(s.table),
		Item:                av,
		ConditionExpression: aws.String("attribute_not_exists(sk)"),
	})
	var conflict *types.ConditionalCheckFailedException
	if errors.As(err, &conflict) {
		return fmt.Errorf("put program %s version %d: %w", v.ID, v.Version, program.ErrVersionConflict)
	}
	if err != nil {
		return fmt.Errorf("put program %s version %d: %w", v.ID, v.Version, err)
	}
	return nil
}

func (s *Programs) GetLatestProgram(ctx context.Context, id string) (program.Version, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :version)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk":      &types.AttributeValueMemberS{Value: ProgramKey(id)},
			":version": &types.AttributeValueMemberS{Value: "VERSION#"},
		},
		ScanIndexForward: aws.Bool(false),
		Limit:            aws.Int32(1),
		ConsistentRead:   aws.Bool(true),
	})
	if err != nil {
		return program.Version{}, fmt.Errorf("query program %s: %w", id, err)
	}
	if len(out.Items) == 0 {
		return program.Version{}, fmt.Errorf("program %s: %w", id, program.ErrProgramNotFound)
	}
	return convertProgramItem(id, out.Items[0])
}

func (s *Programs) GetProgramVersion(ctx context.Context, id string, version int) (program.Version, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(s.table),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: ProgramKey(id)},
			"sk": &types.AttributeValueMemberS{Value: VersionKey(version)},
		},
		ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return program.Version{}, fmt.Errorf("get program %s version %d: %w", id, version, err)
	}
	if len(out.Item) == 0 {
		return program.Version{}, fmt.Errorf("program %s version %d: %w", id, version, program.ErrProgramNotFound)
	}
	return convertProgramItem(id, out.Item)
}

func convertProgramItem(id string, raw map[string]types.AttributeValue) (program.Version, error) {
	var item programItem
	if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
		return program.Version{}, fmt.Errorf("decode program %s: %w", id, err)
	}
	var version int
	if _, err := fmt.Sscanf(item.SK, "VERSION#%d", &version); err != nil {
		return program.Version{}, fmt.Errorf("decode program %s sort key %q: %w", id, item.SK, err)
	}
	created, err := time.Parse(time.RFC3339, item.CreatedAt)
	if err != nil {
		return program.Version{}, fmt.Errorf("decode program %s createdAt: %w", id, err)
	}
	return program.Version{
		ID: id, Version: version, Hash: item.Hash, SpecYAML: item.SpecYAML, GapsSQL: item.GapsSQL,
		DatasetID: item.DatasetID, CreatedBy: item.CreatedBy, CreatedAt: created,
	}, nil
}
