package store

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

type PackChoice struct {
	Packs       []string  `dynamodbav:"packs"`
	ConfirmedBy string    `dynamodbav:"confirmedBy"`
	ConfirmedAt time.Time `dynamodbav:"confirmedAt"`
}

type Packs struct {
	client DynamoAPI
	table  string
}

func NewPacks(client DynamoAPI, table string) *Packs {
	return &Packs{client: client, table: table}
}

func packsKey(family string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: "PACKS#" + family},
		"sk": &types.AttributeValueMemberS{Value: "LATEST"},
	}
}

func (p *Packs) GetPacks(ctx context.Context, family string) (PackChoice, bool, error) {
	out, err := p.client.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(p.table), Key: packsKey(family)})
	if err != nil {
		return PackChoice{}, false, fmt.Errorf("get packs of %s: %w", family, err)
	}
	if len(out.Item) == 0 {
		return PackChoice{}, false, nil
	}
	var c PackChoice
	if err := attributevalue.UnmarshalMap(out.Item, &c); err != nil {
		return PackChoice{}, false, fmt.Errorf("decode packs of %s: %w", family, err)
	}
	return c, true, nil
}

func (p *Packs) PutPacks(ctx context.Context, family string, c PackChoice) error {
	item, err := attributevalue.MarshalMap(c)
	if err != nil {
		return fmt.Errorf("encode packs of %s: %w", family, err)
	}
	for k, v := range packsKey(family) {
		item[k] = v
	}
	if _, err := p.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(p.table), Item: item}); err != nil {
		return fmt.Errorf("put packs of %s: %w", family, err)
	}
	return nil
}
