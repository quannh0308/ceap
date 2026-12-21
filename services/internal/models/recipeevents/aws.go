package recipeevents

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	cwtypes "github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

const (
	SeenSK      = "SEEN"
	MetricEvent = "Events"
)

func SeenPK(recipeID, eventID string) string { return "EVENT#" + recipeID + "#" + eventID }

type SeenAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

// DynamoSeen keeps EVENT# items. The put's condition holds the 24-hour window itself, because a TTL sweep may run
// days late; the ttl attribute only lets the table drop old items.
type DynamoSeen struct {
	DB    SeenAPI
	Table string
}

func (s DynamoSeen) MarkSeen(ctx context.Context, recipeID, eventID string, now time.Time) (bool, error) {
	_, err := s.DB.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(s.Table),
		Item: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: SeenPK(recipeID, eventID)}, "sk": &types.AttributeValueMemberS{Value: SeenSK},
			"seenAt": &types.AttributeValueMemberS{Value: now.Format(time.RFC3339Nano)},
			"ttl":    &types.AttributeValueMemberN{Value: strconv.FormatInt(now.Add(Window).Unix(), 10)},
		},
		ConditionExpression:       aws.String("attribute_not_exists(pk) OR #ttl <= :now"),
		ExpressionAttributeNames:  map[string]string{"#ttl": "ttl"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":now": &types.AttributeValueMemberN{Value: strconv.FormatInt(now.Unix(), 10)}},
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("mark event %s seen: %w", eventID, err)
	}
	return true, nil
}

func (s DynamoSeen) Forget(ctx context.Context, recipeID, eventID string) error {
	_, err := s.DB.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.Table), Key: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: SeenPK(recipeID, eventID)}, "sk": &types.AttributeValueMemberS{Value: SeenSK}}})
	if err != nil {
		return fmt.Errorf("forget event %s: %w", eventID, err)
	}
	return nil
}

type ObjectAPI interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type S3Objects struct {
	Client ObjectAPI
	Bucket string
}

func (o S3Objects) Open(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := o.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(o.Bucket), Key: aws.String(key)})
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", key, err)
	}
	return out.Body, nil
}

func (o S3Objects) PutJSON(ctx context.Context, key string, v any) error {
	body, err := json.Marshal(v)
	if err != nil {
		return err
	}
	_, err = o.Client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(o.Bucket), Key: aws.String(key), Body: bytes.NewReader(body), ContentType: aws.String("application/json")})
	if err != nil {
		return fmt.Errorf("write %s: %w", key, err)
	}
	return nil
}

type FlowAPI interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

type ScoreFlow struct {
	Client  FlowAPI
	Machine string
}

func (f ScoreFlow) StartFlow(ctx context.Context, in mr.FlowInput) error {
	body, err := json.Marshal(in)
	if err != nil {
		return err
	}
	_, err = f.Client.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(f.Machine), Name: aws.String(in.RunID), Input: aws.String(string(body))})
	if err != nil {
		return fmt.Errorf("start the score flow of event run %s: %w", in.RunID, err)
	}
	return nil
}

type MetricAPI interface {
	PutMetricData(ctx context.Context, in *cloudwatch.PutMetricDataInput, opts ...func(*cloudwatch.Options)) (*cloudwatch.PutMetricDataOutput, error)
}

// Metrics counts each event by what the lane did with it, and each refusal by its reason as the blocks count rejects.
type Metrics struct{ Client MetricAPI }

func (m Metrics) Count(ctx context.Context, recipeID, state, reason string) {
	dim := func(kv ...string) []cwtypes.Dimension {
		var out []cwtypes.Dimension
		for i := 0; i+1 < len(kv); i += 2 {
			out = append(out, cwtypes.Dimension{Name: aws.String(kv[i]), Value: aws.String(kv[i+1])})
		}
		return out
	}
	one := func(name string, d []cwtypes.Dimension) cwtypes.MetricDatum {
		return cwtypes.MetricDatum{MetricName: aws.String(name), Value: aws.Float64(1), Unit: cwtypes.StandardUnitCount, Dimensions: d}
	}
	data := []cwtypes.MetricDatum{one(MetricEvent, dim("Recipe", recipeID, "State", state))}
	if reason != "" {
		data = append(data, one("Rejected", dim("Recipe", recipeID, "Block", "events", "Reason", reason)))
	}
	_, err := m.Client.PutMetricData(ctx, &cloudwatch.PutMetricDataInput{Namespace: aws.String(runner.Namespace), MetricData: data})
	if err != nil {
		slog.ErrorContext(ctx, "RecipeEventMetricFailed", "recipe", recipeID, "error", err)
	}
}
