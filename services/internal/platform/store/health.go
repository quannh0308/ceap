package store

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/models/health"
)

// HealthAPI is the part of DynamoDB the health store and the monitor gate use.
type HealthAPI interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
}

// Health reads HEALTH# records and keeps the monitor gate's MONITORCOST# counters.
type Health struct {
	client HealthAPI
	table  string
}

func NewHealth(client HealthAPI, table string) *Health {
	return &Health{client: client, table: table}
}

func hs(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }

func hn(v string) types.AttributeValue { return &types.AttributeValueMemberN{Value: v} }

func costKey(family, sk string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": hs("MONITORCOST#" + family), "sk": hs(sk)}
}

func (h *Health) ListHealth(ctx context.Context, ref string) ([]health.Record, error) {
	in := &dynamodb.QueryInput{TableName: aws.String(h.table), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :t)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": hs("HEALTH#" + ref), ":t": hs("T#")}}
	out := []health.Record{}
	for {
		page, err := h.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("query the health of %s: %w", ref, err)
		}
		for _, item := range page.Items {
			body, ok := item["body"].(*types.AttributeValueMemberS)
			if !ok {
				continue
			}
			var r health.Record
			if err := json.Unmarshal([]byte(body.Value), &r); err != nil {
				return nil, fmt.Errorf("decode a health record of %s: %w", ref, err)
			}
			out = append(out, r)
		}
		if page.LastEvaluatedKey == nil {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

func (h *Health) ReadSkip(ctx context.Context, family string) (string, error) {
	out, err := h.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(h.table), Key: costKey(family, "SKIP")})
	if err != nil {
		return "", fmt.Errorf("read the monitor skip of %s: %w", family, err)
	}
	if v, ok := out.Item["reason"].(*types.AttributeValueMemberS); ok {
		return v.Value, nil
	}
	return "", nil
}

// MarkReady keeps the newest ready time of a family, so an older gate run sees that a later load restarted the quiet time.
func (h *Health) MarkReady(ctx context.Context, family, readyAt string) error {
	_, err := h.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(h.table), Key: costKey(family, "READY"),
		UpdateExpression:          aws.String("SET readyAt = :r"),
		ConditionExpression:       aws.String("attribute_not_exists(readyAt) OR readyAt < :r"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":r": hs(readyAt)}})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return nil
	}
	return err
}

func (h *Health) LastReady(ctx context.Context, family string) (string, error) {
	out, err := h.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(h.table), Key: costKey(family, "READY")})
	if err != nil {
		return "", fmt.Errorf("read the ready time of %s: %w", family, err)
	}
	if v, ok := out.Item["readyAt"].(*types.AttributeValueMemberS); ok {
		return v.Value, nil
	}
	return "", nil
}

// MonthCost is what the monitor job spent on a family this month, in USD.
func (h *Health) MonthCost(ctx context.Context, family string, at time.Time) (float64, error) {
	out, err := h.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(h.table), Key: costKey(family, "M#"+at.UTC().Format("2006-01"))})
	if err != nil {
		return 0, fmt.Errorf("read the monitor cost of %s: %w", family, err)
	}
	v, ok := out.Item["cost"].(*types.AttributeValueMemberN)
	if !ok {
		return 0, nil
	}
	return strconv.ParseFloat(v.Value, 64)
}

// ReserveRun counts one more run today; it says false when the family already has max runs today.
func (h *Health) ReserveRun(ctx context.Context, family string, at time.Time, maxRuns int) (bool, error) {
	_, err := h.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(h.table), Key: costKey(family, "D#"+at.UTC().Format("2006-01-02")),
		UpdateExpression:          aws.String("ADD runs :one"),
		ConditionExpression:       aws.String("attribute_not_exists(runs) OR runs < :max"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":one": hn("1"), ":max": hn(strconv.Itoa(maxRuns))}})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return false, nil
	}
	return err == nil, err
}

func (h *Health) PutSkip(ctx context.Context, family, reason string, at time.Time) error {
	_, err := h.client.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(h.table), Key: costKey(family, "SKIP"),
		UpdateExpression:          aws.String("SET reason = :r, #at = :t"),
		ExpressionAttributeNames:  map[string]string{"#at": "at"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":r": hs(reason), ":t": hs(at.UTC().Format(time.RFC3339))}})
	return err
}
