package appkit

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

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const (
	KeyTTL     = 24 * time.Hour
	StaleAfter = 5 * time.Minute
	keyDone    = "done"
	keyBusy    = "in_progress"
	claimCond  = "attribute_not_exists(#k) OR #e < :now OR (#s = :busy AND #t < :stale)"
)

type KeysAPI interface {
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	DeleteItem(ctx context.Context, in *dynamodb.DeleteItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.DeleteItemOutput, error)
}

type KeyRecord struct {
	Status string
	Reply  app.ChannelReply
}

type KeyStore interface {
	Claim(ctx context.Context, key string, now time.Time) (KeyRecord, bool, error)
	Finish(ctx context.Context, key string, reply app.ChannelReply, now time.Time) error
	Release(ctx context.Context, key string) error
}

type DynamoKeys struct {
	Client KeysAPI
	Table  string
}

func KeysTableName(stage, appID string) string {
	return app.StackName(stage, appID) + "-keys"
}

func (d DynamoKeys) Claim(ctx context.Context, key string, now time.Time) (KeyRecord, bool, error) {
	_, err := d.Client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(d.Table),
		Item: map[string]types.AttributeValue{
			"key": str(key), "status": str(keyBusy), "startedAt": num(now.Unix()), "expiresAt": num(now.Add(KeyTTL).Unix()),
		},
		ConditionExpression:      aws.String(claimCond),
		ExpressionAttributeNames: map[string]string{"#k": "key", "#e": "expiresAt", "#s": "status", "#t": "startedAt"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":now": num(now.Unix()), ":busy": str(keyBusy), ":stale": num(now.Add(-StaleAfter).Unix()),
		},
	})
	var taken *types.ConditionalCheckFailedException
	switch {
	case err == nil:
		return KeyRecord{}, true, nil
	case !errors.As(err, &taken):
		return KeyRecord{}, false, fmt.Errorf("claim key %s: %w", key, err)
	}
	rec, err := d.read(ctx, key)
	return rec, false, err
}

func (d DynamoKeys) read(ctx context.Context, key string) (KeyRecord, error) {
	out, err := d.Client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(d.Table), Key: map[string]types.AttributeValue{"key": str(key)}, ConsistentRead: aws.Bool(true),
	})
	if err != nil {
		return KeyRecord{}, fmt.Errorf("read key %s: %w", key, err)
	}
	rec := KeyRecord{Status: keyBusy}
	if s, ok := out.Item["status"].(*types.AttributeValueMemberS); ok {
		rec.Status = s.Value
	}
	if r, ok := out.Item["reply"].(*types.AttributeValueMemberS); ok {
		if err := json.Unmarshal([]byte(r.Value), &rec.Reply); err != nil {
			return KeyRecord{}, fmt.Errorf("decode stored reply of key %s: %w", key, err)
		}
	}
	return rec, nil
}

func (d DynamoKeys) Finish(ctx context.Context, key string, reply app.ChannelReply, now time.Time) error {
	raw, err := json.Marshal(reply)
	if err != nil {
		return fmt.Errorf("encode reply of key %s: %w", key, err)
	}
	_, err = d.Client.PutItem(ctx, &dynamodb.PutItemInput{
		TableName: aws.String(d.Table),
		Item: map[string]types.AttributeValue{
			"key": str(key), "status": str(keyDone), "reply": str(string(raw)), "expiresAt": num(now.Add(KeyTTL).Unix()),
		},
	})
	if err != nil {
		return fmt.Errorf("store reply of key %s: %w", key, err)
	}
	return nil
}

func (d DynamoKeys) Release(ctx context.Context, key string) error {
	_, err := d.Client.DeleteItem(ctx, &dynamodb.DeleteItemInput{
		TableName: aws.String(d.Table), Key: map[string]types.AttributeValue{"key": str(key)},
		ConditionExpression:       aws.String("#s = :busy"),
		ExpressionAttributeNames:  map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":busy": str(keyBusy)},
	})
	var gone *types.ConditionalCheckFailedException
	if err != nil && !errors.As(err, &gone) {
		return fmt.Errorf("release key %s: %w", key, err)
	}
	return nil
}

func ActOnce(ctx context.Context, keys KeyStore, now time.Time, key string, act func() (app.ChannelReply, error)) (app.ChannelReply, error) {
	rec, claimed, err := keys.Claim(ctx, key, now)
	if err != nil {
		return app.ChannelReply{}, err
	}
	if !claimed {
		return replaySeen(rec), nil
	}
	reply, err := act()
	if err != nil {
		return reply, errors.Join(err, keys.Release(ctx, key))
	}
	_ = keys.Finish(ctx, key, reply, now)
	return reply, nil
}

func replaySeen(rec KeyRecord) app.ChannelReply {
	if rec.Status != keyDone {
		return app.ChannelReply{Contract: app.Contract, Status: app.StatusBusy, Result: json.RawMessage(`{"error":"in_progress"}`)}
	}
	return rec.Reply
}

func str(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }

func num(v int64) types.AttributeValue {
	return &types.AttributeValueMemberN{Value: strconv.FormatInt(v, 10)}
}
