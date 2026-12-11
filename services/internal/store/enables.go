package store

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type AppEnable struct {
	ProgramID string    `dynamodbav:"programId"`
	AppID     string    `dynamodbav:"appId"`
	EnabledBy string    `dynamodbav:"enabledBy"`
	EnabledAt time.Time `dynamodbav:"enabledAt"`
}

type enableItem struct {
	AppEnable
	PK     string `dynamodbav:"pk"`
	SK     string `dynamodbav:"sk"`
	GSI1PK string `dynamodbav:"gsi1pk"`
	GSI1SK string `dynamodbav:"gsi1sk"`
}

type Enables struct {
	client AppAPI
	table  string
}

func NewEnables(client AppAPI, table string) *Enables {
	return &Enables{client: client, table: table}
}

func AppProgramsKey(appID string) string { return AppKey(appID) + "#PROGRAMS" }

func (s *Enables) buildKey(programID, appID string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: ProgramKey(programID)}, "sk": &types.AttributeValueMemberS{Value: AppKey(appID)},
	}
}

func (s *Enables) PutAppEnable(ctx context.Context, e AppEnable) error {
	e.EnabledAt = e.EnabledAt.UTC()
	item, err := attributevalue.MarshalMap(enableItem{
		AppEnable: e, PK: ProgramKey(e.ProgramID), SK: AppKey(e.AppID), GSI1PK: AppProgramsKey(e.AppID), GSI1SK: ProgramKey(e.ProgramID),
	})
	if err != nil {
		return fmt.Errorf("encode enable %s for %s: %w", e.AppID, e.ProgramID, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item}); err != nil {
		return fmt.Errorf("enable %s for %s: %w", e.AppID, e.ProgramID, err)
	}
	return nil
}

func (s *Enables) DeleteAppEnable(ctx context.Context, programID, appID string) (bool, error) {
	out, err := s.client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String(s.table), Key: s.buildKey(programID, appID), ReturnValues: types.ReturnValueAllOld,
	})
	if err != nil {
		return false, fmt.Errorf("disable %s for %s: %w", appID, programID, err)
	}
	return len(out.Attributes) > 0, nil
}

func (s *Enables) ListProgramApps(ctx context.Context, programID string) ([]AppEnable, error) {
	out, err := s.client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(s.table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :app)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: ProgramKey(programID)}, ":app": &types.AttributeValueMemberS{Value: "APP#"},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("list apps of %s: %w", programID, err)
	}
	return decodeEnables(out.Items)
}

func (s *Enables) ListAppPrograms(ctx context.Context, appID string) ([]AppEnable, error) {
	items, err := queryIndex(ctx, s.client, s.table, AppProgramsKey(appID))
	if err != nil {
		return nil, fmt.Errorf("list programs of %s: %w", appID, err)
	}
	return decodeEnables(items)
}

func decodeEnables(items []map[string]types.AttributeValue) ([]AppEnable, error) {
	out := make([]AppEnable, 0, len(items))
	for _, raw := range items {
		var e AppEnable
		if err := attributevalue.UnmarshalMap(raw, &e); err != nil {
			return nil, fmt.Errorf("decode enable: %w", err)
		}
		out = append(out, e)
	}
	return out, nil
}

func queryIndex(ctx context.Context, client AppAPI, table, partition string) ([]map[string]types.AttributeValue, error) {
	var items []map[string]types.AttributeValue
	var start map[string]types.AttributeValue
	for {
		out, err := client.Query(ctx, &dynamodb.QueryInput{
			TableName: aws.String(table), IndexName: aws.String(RunIndex), ExclusiveStartKey: start,
			KeyConditionExpression:    aws.String("gsi1pk = :pk"),
			ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: partition}},
		})
		if err != nil {
			return nil, err
		}
		items = append(items, out.Items...)
		if start = out.LastEvaluatedKey; start == nil {
			return items, nil
		}
	}
}
