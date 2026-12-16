package store

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/understand/need"
)

const (
	requestPrefix = "REQUEST#"
	ownerKey      = "OWNER"
)

type NeedAPI interface {
	CheckAPI
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
}

type Needs struct {
	client NeedAPI
	table  string
}

type needItem struct {
	PK        string    `dynamodbav:"pk"`
	SK        string    `dynamodbav:"sk"`
	Source    string    `dynamodbav:"source,omitempty"`
	What      string    `dynamodbav:"what,omitempty"`
	Why       string    `dynamodbav:"why,omitempty"`
	Column    string    `dynamodbav:"column,omitempty"`
	Type      string    `dynamodbav:"type,omitempty"`
	Personal  bool      `dynamodbav:"personal,omitempty"`
	Status    string    `dynamodbav:"status"`
	Channel   string    `dynamodbav:"channel,omitempty"`
	SentAt    time.Time `dynamodbav:"sentAt,omitempty"`
	UpdatedBy string    `dynamodbav:"updatedBy,omitempty"`
	Rows      int64     `dynamodbav:"rows,omitempty"`
	Unlocks   []string  `dynamodbav:"unlocks,omitempty"`
	URL       string    `dynamodbav:"url,omitempty"`
	Secret    string    `dynamodbav:"secretName,omitempty"`
}

func NewNeeds(client NeedAPI, table string) *Needs {
	return &Needs{client: client, table: table}
}

func NeedKey(datasetID string) string {
	return "NEED#" + datasetID
}

func (s *Needs) ListNeeds(ctx context.Context, datasetID string) ([]need.Need, []need.Request, error) {
	in := &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: NeedKey(datasetID)}},
		ConsistentRead:            aws.Bool(true),
	}
	var needs []need.Need
	var requests []need.Request
	for {
		page, err := s.client.Query(ctx, in)
		if err != nil {
			return nil, nil, fmt.Errorf("list needs of %s: %w", datasetID, err)
		}
		for _, raw := range page.Items {
			var item needItem
			if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
				return nil, nil, fmt.Errorf("decode need of %s: %w", datasetID, err)
			}
			needs, requests = sortNeedItem(item, needs, requests)
		}
		if len(page.LastEvaluatedKey) == 0 {
			return needs, requests, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

func (s *Needs) PutNeed(ctx context.Context, datasetID string, n need.Need) error {
	item := needItem{PK: NeedKey(datasetID), SK: n.ID, Source: n.Source, What: n.What, Why: n.Why, Status: n.Status}
	if n.Suggested != nil {
		item.Column, item.Type, item.Personal = n.Suggested.Column, n.Suggested.Type, n.Suggested.Personal
	}
	return s.put(ctx, datasetID, item)
}

func (s *Needs) PutRequest(ctx context.Context, datasetID string, r need.Request) error {
	return s.put(ctx, datasetID, needItem{PK: NeedKey(datasetID), SK: requestPrefix + r.NeedID, Status: r.Status,
		Channel: r.Channel, SentAt: r.SentAt, UpdatedBy: r.UpdatedBy, What: r.What, Rows: r.Rows, Unlocks: r.Unlocks})
}

func (s *Needs) put(ctx context.Context, datasetID string, item needItem) error {
	raw, err := attributevalue.MarshalMap(item)
	if err != nil {
		return fmt.Errorf("encode need %s of %s: %w", item.SK, datasetID, err)
	}
	if _, err := s.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: raw}); err != nil {
		return fmt.Errorf("put need %s of %s: %w", item.SK, datasetID, err)
	}
	return nil
}

func (s *Needs) GetOwner(ctx context.Context, datasetID string) (need.Owner, error) {
	out, err := s.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), ConsistentRead: aws.Bool(true),
		Key: map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: NeedKey(datasetID)}, "sk": &types.AttributeValueMemberS{Value: ownerKey}}})
	if err != nil {
		return need.Owner{}, fmt.Errorf("get owner of %s: %w", datasetID, err)
	}
	if len(out.Item) == 0 {
		return need.Owner{Channel: need.ChannelCopy}, nil
	}
	var item needItem
	if err := attributevalue.UnmarshalMap(out.Item, &item); err != nil {
		return need.Owner{}, fmt.Errorf("decode owner of %s: %w", datasetID, err)
	}
	return need.Owner{Channel: item.Channel, URL: item.URL, SecretName: item.Secret}, nil
}

func (s *Needs) PutOwner(ctx context.Context, datasetID string, o need.Owner) error {
	return s.put(ctx, datasetID, needItem{PK: NeedKey(datasetID), SK: ownerKey, Status: "set", Channel: o.Channel, URL: o.URL, Secret: o.SecretName})
}

func sortNeedItem(item needItem, needs []need.Need, requests []need.Request) ([]need.Need, []need.Request) {
	if id, ok := strings.CutPrefix(item.SK, requestPrefix); ok {
		return needs, append(requests, need.Request{NeedID: id, Channel: item.Channel, Status: item.Status, SentAt: item.SentAt,
			UpdatedBy: item.UpdatedBy, What: item.What, Rows: item.Rows, Unlocks: item.Unlocks})
	}
	if item.SK == ownerKey {
		return needs, requests
	}
	return append(needs, need.Need{ID: item.SK, Source: item.Source, What: item.What, Why: item.Why, Status: item.Status,
		Effect:    need.Effect{Text: "Not measured: proposed by the language model."},
		Suggested: &need.Suggestion{Column: item.Column, Type: item.Type, Personal: item.Personal}}), requests
}
