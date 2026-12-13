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

	"github.com/quannh0308/ceap/services/internal/need"
)

const requestPrefix = "REQUEST#"

type Needs struct {
	client CheckAPI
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
}

func NewNeeds(client CheckAPI, table string) *Needs {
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
			if id, ok := strings.CutPrefix(item.SK, requestPrefix); ok {
				requests = append(requests, need.Request{NeedID: id, Channel: item.Channel, Status: item.Status, SentAt: item.SentAt,
					UpdatedBy: item.UpdatedBy, What: item.What, Rows: item.Rows, Unlocks: item.Unlocks})
				continue
			}
			needs = append(needs, need.Need{ID: item.SK, Source: item.Source, What: item.What, Why: item.Why, Status: item.Status,
				Effect:    need.Effect{Text: "Not measured: proposed by the language model."},
				Suggested: &need.Suggestion{Column: item.Column, Type: item.Type, Personal: item.Personal}})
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
