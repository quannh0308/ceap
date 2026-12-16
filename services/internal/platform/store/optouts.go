package store

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	OptOutAll     = "ALL"
	optOutPrefix  = "OPTOUT#"
	batchGetLimit = 100
	batchRetries  = 5
)

var ErrOptOutsUnread = errors.New("opt-outs left unread")

type OptOutAPI interface {
	BatchGetItem(ctx context.Context, in *dynamodb.BatchGetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.BatchGetItemOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
}

type OptOuts struct {
	client OptOutAPI
	table  string
}

func NewOptOuts(client OptOutAPI, table string) *OptOuts {
	return &OptOuts{client: client, table: table}
}

func OptOutKey(personKey string) string { return optOutPrefix + personKey }

func OptOutScope(programID string) string {
	if programID == "" {
		return OptOutAll
	}
	return ProgramKey(programID)
}

func (s *OptOuts) PutOptOut(ctx context.Context, personKey, programID, actionID string, at time.Time) error {
	_, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: map[string]types.AttributeValue{
		"pk":        &types.AttributeValueMemberS{Value: OptOutKey(personKey)},
		"sk":        &types.AttributeValueMemberS{Value: OptOutScope(programID)},
		"actionId":  &types.AttributeValueMemberS{Value: actionID},
		"createdAt": &types.AttributeValueMemberS{Value: at.UTC().Format(time.RFC3339)},
	}})
	if err != nil {
		return fmt.Errorf("put opt-out for action %s: %w", actionID, err)
	}
	return nil
}

func buildOptOutKeys(programID string, personKeys []string) []map[string]types.AttributeValue {
	var keys []map[string]types.AttributeValue
	for _, p := range slices.Compact(slices.Sorted(slices.Values(personKeys))) {
		for _, scope := range []string{OptOutScope(programID), OptOutAll} {
			keys = append(keys, map[string]types.AttributeValue{
				"pk": &types.AttributeValueMemberS{Value: OptOutKey(p)}, "sk": &types.AttributeValueMemberS{Value: scope},
			})
		}
	}
	return keys
}

func (s *OptOuts) FindOptedOut(ctx context.Context, programID string, personKeys []string) (map[string]bool, error) {
	keys := buildOptOutKeys(programID, personKeys)
	found := map[string]bool{}
	for start := 0; start < len(keys); start += batchGetLimit {
		if err := s.readBatch(ctx, keys[start:min(start+batchGetLimit, len(keys))], found); err != nil {
			return nil, err
		}
	}
	return found, nil
}

func (s *OptOuts) readBatch(ctx context.Context, keys []map[string]types.AttributeValue, found map[string]bool) error {
	request := map[string]types.KeysAndAttributes{s.table: {Keys: keys, ConsistentRead: aws.Bool(true), ProjectionExpression: aws.String("pk")}}
	for range batchRetries {
		out, err := s.client.BatchGetItem(ctx, &dynamodb.BatchGetItemInput{RequestItems: request})
		if err != nil {
			return fmt.Errorf("read opt-outs: %w", err)
		}
		for _, item := range out.Responses[s.table] {
			if pk, ok := item["pk"].(*types.AttributeValueMemberS); ok {
				found[strings.TrimPrefix(pk.Value, optOutPrefix)] = true
			}
		}
		if len(out.UnprocessedKeys[s.table].Keys) == 0 {
			return nil
		}
		request = out.UnprocessedKeys
	}
	return fmt.Errorf("read opt-outs after %d tries: %w", batchRetries, ErrOptOutsUnread)
}
