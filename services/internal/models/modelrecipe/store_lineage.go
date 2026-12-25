package modelrecipe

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

// Lineage ties one model version to the data version it learned from; it reads both ways.
type Lineage struct {
	Table        string    `json:"table" dynamodbav:"table"`
	DataVersion  int       `json:"dataVersion" dynamodbav:"dataVersion"`
	Ref          string    `json:"ref" dynamodbav:"ref"`
	RecipeID     string    `json:"recipeId" dynamodbav:"recipeId"`
	ModelVersion int       `json:"modelVersion" dynamodbav:"modelVersion"`
	At           time.Time `json:"at" dynamodbav:"at"`
}

func LineageKey(table string, dataVersion int) string {
	return fmt.Sprintf("%s%s#%06d", LineagePrefix, table, dataVersion)
}

func (s *Store) PutLineage(ctx context.Context, l Lineage) error {
	if l.At.IsZero() {
		l.At = s.Now().UTC()
	}
	return s.putNew(ctx, LineageKey(l.Table, l.DataVersion), fmt.Sprintf("%s#%06d", l.Ref, l.ModelVersion), l)
}

func (s *Store) LineageOf(ctx context.Context, table string, dataVersion int) ([]Lineage, error) {
	items, err := s.query(ctx, LineageKey(table, dataVersion), "", true, 0)
	if err != nil {
		return nil, err
	}
	out := []Lineage{}
	err = attributevalue.UnmarshalListOfMaps(items, &out)
	return out, err
}

// SageMakerSlot is one lease of the account-wide count of SageMaker jobs of one instance type and capacity type.
type SageMakerSlot struct {
	Pool   string    `json:"pool" dynamodbav:"pool"`
	N      int       `json:"n" dynamodbav:"n"`
	Holder string    `json:"holder" dynamodbav:"holder"`
	Until  time.Time `json:"until" dynamodbav:"until"`
	TTL    int64     `json:"-" dynamodbav:"ttl"`
}

var ErrSlotTaken = errors.New("the SageMaker slot is held")

func SlotPoolKey(pool string) string { return SlotsKey + "#" + pool }
func slotKey(n int) string           { return fmt.Sprintf("%s%03d", SlotPrefix, n) }

func attrS(v string) types.AttributeValue { return &types.AttributeValueMemberS{Value: v} }

// TakeSageMakerSlot leases slot n of a pool until a time, when it is free, its last lease ran out, or the holder has it already.
func (s *Store) TakeSageMakerSlot(ctx context.Context, sl SageMakerSlot) error {
	sl.Until = sl.Until.UTC()
	sl.TTL = sl.Until.Add(24 * time.Hour).Unix()
	item, err := attributevalue.MarshalMap(sl)
	if err != nil {
		return fmt.Errorf("encode slot: %w", err)
	}
	item["pk"], item["sk"] = attrS(SlotPoolKey(sl.Pool)), attrS(slotKey(sl.N))
	_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item,
		ConditionExpression:       aws.String("attribute_not_exists(sk) OR #u < :t OR #h = :me"),
		ExpressionAttributeNames:  map[string]string{"#u": "until", "#h": "holder"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":t": attrS(s.Now().UTC().Format(time.RFC3339Nano)), ":me": attrS(sl.Holder)}})
	var taken *types.ConditionalCheckFailedException
	if errors.As(err, &taken) {
		return ErrSlotTaken
	}
	return err
}

// ReleaseSageMakerSlot ends a lease, only while the holder still has it.
func (s *Store) ReleaseSageMakerSlot(ctx context.Context, pool string, n int, holder string) error {
	_, err := s.db.DeleteItem(ctx, &dynamodb.DeleteItemInput{TableName: aws.String(s.table), Key: key(SlotPoolKey(pool), slotKey(n)),
		ConditionExpression: aws.String("#h = :me"), ExpressionAttributeNames: map[string]string{"#h": "holder"},
		ExpressionAttributeValues: map[string]types.AttributeValue{":me": attrS(holder)}})
	var gone *types.ConditionalCheckFailedException
	if errors.As(err, &gone) {
		return nil
	}
	return err
}
