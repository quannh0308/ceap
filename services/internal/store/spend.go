package store

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	microPerUSD = 1e6
	spendTTL    = 8 * 24 * time.Hour
	spendDay    = "2006-01-02"
)

type Spend struct {
	client DynamoAPI
	table  string
}

func NewSpend(client DynamoAPI, table string) *Spend {
	return &Spend{client: client, table: table}
}

func SpendKey(programID string) string { return "BUDGET#" + programID + "#api_spend" }

func (s *Spend) spendItemKey(programID string, day time.Time) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: SpendKey(programID)},
		"sk": &types.AttributeValueMemberS{Value: "DAY#" + day.UTC().Format(spendDay)},
	}
}

func (s *Spend) ReadSpend(ctx context.Context, programID string, day time.Time) (float64, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: s.spendItemKey(programID, day), ConsistentRead: aws.Bool(true)})
	if err != nil {
		return 0, fmt.Errorf("read spend of %s: %w", programID, err)
	}
	n, ok := out.Item["microUsd"].(*types.AttributeValueMemberN)
	if !ok {
		return 0, nil
	}
	micro, err := strconv.ParseInt(n.Value, 10, 64)
	if err != nil {
		return 0, fmt.Errorf("read spend of %s: %w", programID, err)
	}
	return float64(micro) / microPerUSD, nil
}

func (s *Spend) AddSpend(ctx context.Context, programID string, day time.Time, usd float64) error {
	micro := int64(math.Ceil(usd * microPerUSD))
	if micro <= 0 {
		return nil
	}
	ttl := day.UTC().Truncate(24 * time.Hour).Add(spendTTL).Unix()
	_, err := s.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(s.table), Key: s.spendItemKey(programID, day),
		UpdateExpression:         aws.String("ADD microUsd :n SET #ttl = :ttl"),
		ExpressionAttributeNames: map[string]string{"#ttl": "ttl"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":n": &types.AttributeValueMemberN{Value: strconv.FormatInt(micro, 10)}, ":ttl": &types.AttributeValueMemberN{Value: strconv.FormatInt(ttl, 10)},
		},
	})
	if err != nil {
		return fmt.Errorf("add spend of %s: %w", programID, err)
	}
	return nil
}
