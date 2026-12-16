package arbiter

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	codeConditionFailed = "ConditionalCheckFailed"
	codeConflict        = "TransactionConflict"
	notExists           = "attribute_not_exists(sk)"
)

type DynamoAPI interface {
	TransactWriteItems(ctx context.Context, in *dynamodb.TransactWriteItemsInput, opts ...func(*dynamodb.Options)) (*dynamodb.TransactWriteItemsOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
}

type DynamoBudgets struct {
	client DynamoAPI
	table  string
}

func NewDynamoBudgets(client DynamoAPI, table string) *DynamoBudgets {
	return &DynamoBudgets{client: client, table: table}
}

func ttlOf(day string) (string, error) {
	t, err := time.Parse(DayLayout, day)
	if err != nil {
		return "", fmt.Errorf("budget day %q: %w", day, err)
	}
	return strconv.FormatInt(t.Add(BudgetTTL).Unix(), 10), nil
}

func (d *DynamoBudgets) buildIncrement(k BudgetKey, day, ttl string) types.TransactWriteItem {
	if k.TTL != 0 {
		ttl = strconv.FormatInt(k.TTL, 10)
	}
	return types.TransactWriteItem{Update: &types.Update{
		TableName: aws.String(d.table),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: k.PK}, "sk": &types.AttributeValueMemberS{Value: k.sortKey(day)},
		},
		UpdateExpression:         aws.String("ADD #used :one SET #cap = :cap, #ttl = :ttl"),
		ConditionExpression:      aws.String("attribute_not_exists(#used) OR #used < :cap"),
		ExpressionAttributeNames: map[string]string{"#used": "used", "#cap": "cap", "#ttl": "ttl"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":one": &types.AttributeValueMemberN{Value: "1"}, ":cap": &types.AttributeValueMemberN{Value: strconv.Itoa(k.Cap)},
			":ttl": &types.AttributeValueMemberN{Value: ttl},
		},
	}}
}

func (d *DynamoBudgets) Reserve(ctx context.Context, r Reservation) (Outcome, error) {
	ttl, err := ttlOf(r.Day)
	if err != nil {
		return Outcome{}, err
	}
	item, err := store.MarshalAction(&r.Action)
	if err != nil {
		return Outcome{}, err
	}
	writes := make([]types.TransactWriteItem, 0, len(r.Keys)+1)
	for _, k := range r.Keys {
		writes = append(writes, d.buildIncrement(k, r.Day, ttl))
	}
	writes = append(writes, types.TransactWriteItem{Put: &types.Put{TableName: aws.String(d.table), Item: item, ConditionExpression: aws.String(notExists)}})
	_, err = d.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	var cancelled *types.TransactionCanceledException
	if !errors.As(err, &cancelled) {
		if err != nil {
			return Outcome{}, fmt.Errorf("reserve budget for action %s: %w", r.Action.ActionID, err)
		}
		return Outcome{OK: true}, nil
	}
	return d.explainCancel(ctx, r, cancelled.CancellationReasons)
}

func (d *DynamoBudgets) explainCancel(ctx context.Context, r Reservation, reasons []types.CancellationReason) (Outcome, error) {
	for i, reason := range reasons {
		code := aws.ToString(reason.Code)
		switch {
		case code == codeConflict:
			return Outcome{}, fmt.Errorf("reserve budget for action %s: %w", r.Action.ActionID, ErrContention)
		case code != codeConditionFailed:
			continue
		case i == len(r.Keys):
			return d.readExisting(ctx, r.Action)
		default:
			return Outcome{Full: r.Keys[i].PK}, nil
		}
	}
	return Outcome{}, fmt.Errorf("reserve budget for action %s: the transaction was cancelled: %w", r.Action.ActionID, ErrContention)
}

func (d *DynamoBudgets) Defer(ctx context.Context, a store.Action) (Outcome, error) {
	item, err := store.MarshalAction(&a)
	if err != nil {
		return Outcome{}, err
	}
	_, err = d.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(d.table), Item: item, ConditionExpression: aws.String(notExists)})
	var exists *types.ConditionalCheckFailedException
	if errors.As(err, &exists) {
		return d.readExisting(ctx, a)
	}
	if err != nil {
		return Outcome{}, fmt.Errorf("defer action %s: %w", a.ActionID, err)
	}
	return Outcome{OK: true}, nil
}

func (d *DynamoBudgets) readExisting(ctx context.Context, a store.Action) (Outcome, error) {
	out, err := d.client.GetItem(ctx, &dynamodb.GetItemInput{
		TableName: aws.String(d.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: store.RunKey(a.RunID)}, "sk": &types.AttributeValueMemberS{Value: store.ActionKey(a.ActionID)},
		},
	})
	if err != nil {
		return Outcome{}, fmt.Errorf("read action %s: %w", a.ActionID, err)
	}
	stored, err := store.UnmarshalAction(out.Item)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{Exists: true, Status: stored.Status}, nil
}

func (d *DynamoBudgets) buildDecrement(k BudgetKey, day string) types.TransactWriteItem {
	return types.TransactWriteItem{Update: &types.Update{
		TableName: aws.String(d.table),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: k.PK}, "sk": &types.AttributeValueMemberS{Value: k.sortKey(day)},
		},
		UpdateExpression:          aws.String("ADD #used :minus"),
		ConditionExpression:       aws.String("#used > :zero"),
		ExpressionAttributeNames:  map[string]string{"#used": "used"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":minus": &types.AttributeValueMemberN{Value: "-1"}, ":zero": &types.AttributeValueMemberN{Value: "0"}},
	}}
}

func (d *DynamoBudgets) Preempt(ctx context.Context, day string, keys []BudgetKey, a store.Action) (bool, error) {
	writes := make([]types.TransactWriteItem, 0, len(keys)+1)
	for _, k := range keys {
		writes = append(writes, d.buildDecrement(k, day))
	}
	writes = append(writes, types.TransactWriteItem{Update: &types.Update{
		TableName: aws.String(d.table),
		Key: map[string]types.AttributeValue{
			"pk": &types.AttributeValueMemberS{Value: store.RunKey(a.RunID)}, "sk": &types.AttributeValueMemberS{Value: store.ActionKey(a.ActionID)},
		},
		UpdateExpression:         aws.String("SET #s = :to, reason = :r"),
		ConditionExpression:      aws.String("#s = :from"),
		ExpressionAttributeNames: map[string]string{"#s": "status"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":to": &types.AttributeValueMemberS{Value: store.StatusDeferred}, ":from": &types.AttributeValueMemberS{Value: store.StatusAllowed},
			":r": &types.AttributeValueMemberS{Value: ReasonPreempted},
		},
	}})
	_, err := d.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	var cancelled *types.TransactionCanceledException
	if errors.As(err, &cancelled) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("drop action %s: %w", a.ActionID, err)
	}
	return true, nil
}

func (d *DynamoBudgets) Release(ctx context.Context, day string, keys []BudgetKey) error {
	writes := make([]types.TransactWriteItem, 0, len(keys))
	for _, k := range keys {
		writes = append(writes, d.buildDecrement(k, day))
	}
	_, err := d.client.TransactWriteItems(ctx, &dynamodb.TransactWriteItemsInput{TransactItems: writes})
	var cancelled *types.TransactionCanceledException
	if errors.As(err, &cancelled) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("release budget for %s: %w", day, err)
	}
	return nil
}
