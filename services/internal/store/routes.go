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

const routeDayTTL = 48 * time.Hour

type Routes struct {
	client DynamoAPI
	table  string
}

type routeDayItem struct {
	PK       string `dynamodbav:"pk"`
	SK       string `dynamodbav:"sk"`
	ActionID string `dynamodbav:"actionId"`
	TTL      int64  `dynamodbav:"ttl"`
}

func NewRoutes(client DynamoAPI, table string) *Routes { return &Routes{client: client, table: table} }

func RouteKey(program, subject string) string { return "ROUTE#" + program + "#" + subject }

func (s *Routes) ClaimRouteDay(ctx context.Context, program, subject, actionID string, day time.Time) (bool, error) {
	start := day.UTC().Truncate(24 * time.Hour)
	item, err := attributevalue.MarshalMap(routeDayItem{
		PK: RouteKey(program, subject), SK: "DAY#" + start.Format(time.DateOnly), ActionID: actionID,
		TTL: start.Add(routeDayTTL).Unix(),
	})
	if err != nil {
		return false, fmt.Errorf("encode route day %s: %w", actionID, err)
	}
	_, err = s.client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)"),
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim route day %s: %w", actionID, err)
	}
	return true, nil
}
