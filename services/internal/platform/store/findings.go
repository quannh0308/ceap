package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/understand/check"
)

type FindingAPI interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
}

type Findings struct {
	client FindingAPI
	table  string
}

type findingItem struct {
	CheckID  string           `dynamodbav:"sk"`
	Kind     string           `dynamodbav:"kind"`
	Column   string           `dynamodbav:"column"`
	Source   string           `dynamodbav:"source"`
	Failing  int64            `dynamodbav:"failing"`
	Rows     int64            `dynamodbav:"rows"`
	Share    float64          `dynamodbav:"share"`
	Examples string           `dynamodbav:"examples"`
	Previous *int64           `dynamodbav:"previous,omitempty"`
	Note     string           `dynamodbav:"note,omitempty"`
	Fillable *float64         `dynamodbav:"fillable,omitempty"`
	Tiers    map[string]int64 `dynamodbav:"tiers,omitempty"`
	Joined   string           `dynamodbav:"joined,omitempty"`
	PinSQL   string           `dynamodbav:"pinSql,omitempty"`
	Reversed int64            `dynamodbav:"reversed,omitempty"`
}

func NewFindings(client FindingAPI, table string) *Findings {
	return &Findings{client: client, table: table}
}

func FindingKey(datasetID string, version int) string {
	return fmt.Sprintf("FINDING#%s#%06d", datasetID, version)
}

func (s *Findings) ListFindings(ctx context.Context, datasetID string, version int) ([]check.Finding, error) {
	in := &dynamodb.QueryInput{
		TableName:                 aws.String(s.table),
		KeyConditionExpression:    aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: FindingKey(datasetID, version)}},
	}
	var out []check.Finding
	for {
		page, err := s.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list findings of %s version %d: %w", datasetID, version, err)
		}
		for _, raw := range page.Items {
			f, err := decodeFinding(raw)
			if err != nil {
				return nil, fmt.Errorf("decode finding of %s: %w", datasetID, err)
			}
			out = append(out, f)
		}
		if len(page.LastEvaluatedKey) == 0 {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}

func decodeFinding(raw map[string]types.AttributeValue) (check.Finding, error) {
	var item findingItem
	if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
		return check.Finding{}, err
	}
	examples := []map[string]string{}
	if item.Examples != "" {
		if err := json.Unmarshal([]byte(item.Examples), &examples); err != nil {
			return check.Finding{}, fmt.Errorf("examples of %s: %w", item.CheckID, err)
		}
	}
	share := item.Share
	if item.Reversed > 0 && item.Failing > 0 {
		share *= float64(item.Failing-item.Reversed) / float64(item.Failing)
	}
	return check.Finding{
		CheckID: item.CheckID, Kind: item.Kind, Column: item.Column, Source: item.Source, Failing: item.Failing - item.Reversed,
		Rows: item.Rows, Share: share, Examples: examples, Previous: item.Previous, Note: item.Note,
		Fillable: item.Fillable, Tiers: item.Tiers, Joined: item.Joined, PinSQL: item.PinSQL, Reversed: item.Reversed,
	}, nil
}
