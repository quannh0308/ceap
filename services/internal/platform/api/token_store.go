package api

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const tokenTTL = 7 * 24 * time.Hour

type DynamoTokens struct {
	Client store.DynamoAPI
	Table  string
}

type tokenItem struct {
	PK        string   `dynamodbav:"pk"`
	SK        string   `dynamodbav:"sk"`
	ID        string   `dynamodbav:"id"`
	Hash      []byte   `dynamodbav:"hash,omitempty"`
	Granter   string   `dynamodbav:"granter"`
	ProgramID string   `dynamodbav:"programId"`
	Tools     []string `dynamodbav:"tools,stringset"`
	UsesLeft  int      `dynamodbav:"usesLeft"`
	ExpiresAt string   `dynamodbav:"expiresAt"`
	CreatedAt string   `dynamodbav:"createdAt"`
	Revoked   bool     `dynamodbav:"revoked"`
	Label     string   `dynamodbav:"label"`
	TTL       int64    `dynamodbav:"ttl"`
}

func tokenKey(id string) map[string]types.AttributeValue {
	return map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "TOKEN#" + id}, "sk": &types.AttributeValueMemberS{Value: "TOKEN"}}
}

func buildTokenItems(t *ApprovalToken) (item, index tokenItem) {
	item = tokenItem{
		PK: "TOKEN#" + t.ID, SK: "TOKEN", ID: t.ID, Hash: t.Hash, Granter: t.Granter, ProgramID: t.ProgramID, Tools: t.Tools,
		UsesLeft: t.UsesLeft, ExpiresAt: t.ExpiresAt.UTC().Format(time.RFC3339), CreatedAt: t.CreatedAt.UTC().Format(time.RFC3339),
		Revoked: t.Revoked, Label: t.Label, TTL: t.ExpiresAt.Add(tokenTTL).Unix(),
	}
	index = item
	index.PK, index.SK, index.Hash = "GRANTER#"+t.Granter, "TOKEN#"+t.ID, nil
	return item, index
}

func convertTokenItem(item *tokenItem) ApprovalToken {
	expires, _ := time.Parse(time.RFC3339, item.ExpiresAt)
	created, _ := time.Parse(time.RFC3339, item.CreatedAt)
	return ApprovalToken{
		ID: item.ID, Hash: item.Hash, Granter: item.Granter, ProgramID: item.ProgramID, Tools: item.Tools, UsesLeft: item.UsesLeft,
		ExpiresAt: expires, CreatedAt: created, Revoked: item.Revoked, Label: item.Label,
	}
}

func (d *DynamoTokens) PutToken(ctx context.Context, t ApprovalToken) error {
	item, index := buildTokenItems(&t)
	for _, it := range []*tokenItem{&item, &index} {
		av, err := attributevalue.MarshalMap(it)
		if err != nil {
			return fmt.Errorf("encode token %s: %w", t.ID, err)
		}
		if _, err := d.Client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(d.Table), Item: av}); err != nil {
			return fmt.Errorf("put token %s: %w", t.ID, err)
		}
	}
	return nil
}

func (d *DynamoTokens) ListTokens(ctx context.Context, granter string) ([]ApprovalToken, error) {
	out, err := d.Client.Query(ctx, &dynamodb.QueryInput{
		TableName:              aws.String(d.Table),
		KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :token)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: "GRANTER#" + granter}, ":token": &types.AttributeValueMemberS{Value: "TOKEN#"},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("list tokens: %w", err)
	}
	tokens := make([]ApprovalToken, 0, len(out.Items))
	for _, raw := range out.Items {
		var item tokenItem
		if err := attributevalue.UnmarshalMap(raw, &item); err != nil {
			return nil, fmt.Errorf("decode token: %w", err)
		}
		tokens = append(tokens, convertTokenItem(&item))
	}
	return tokens, nil
}

func (d *DynamoTokens) RevokeToken(ctx context.Context, granter, id string) error {
	_, err := d.Client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(d.Table), Key: tokenKey(id),
		UpdateExpression:          aws.String("SET revoked = :yes"),
		ConditionExpression:       aws.String("granter = :granter"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":yes": &types.AttributeValueMemberBOOL{Value: true}, ":granter": &types.AttributeValueMemberS{Value: granter}},
	})
	var failed *types.ConditionalCheckFailedException
	if errors.As(err, &failed) {
		return fmt.Errorf("token %s: %w", id, ErrTokenNotFound)
	}
	if err != nil {
		return fmt.Errorf("revoke token %s: %w", id, err)
	}
	index := map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: "GRANTER#" + granter}, "sk": &types.AttributeValueMemberS{Value: "TOKEN#" + id}}
	_, err = d.Client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(d.Table), Key: index, UpdateExpression: aws.String("SET revoked = :yes"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":yes": &types.AttributeValueMemberBOOL{Value: true}},
	})
	if err != nil {
		return fmt.Errorf("revoke token %s index: %w", id, err)
	}
	return nil
}

func (d *DynamoTokens) UseToken(ctx context.Context, id string, hash []byte, scope TokenScope, now time.Time) (ApprovalToken, error) {
	out, err := d.Client.UpdateItem(ctx, &dynamodb.UpdateItemInput{
		TableName: aws.String(d.Table), Key: tokenKey(id),
		UpdateExpression: aws.String("SET usesLeft = usesLeft - :one"),
		ConditionExpression: aws.String(strings.Join([]string{
			"usesLeft > :zero", "revoked = :no", "expiresAt > :now", "#hash = :hash", "programId = :program", "contains(tools, :tool)",
		}, " AND ")),
		ExpressionAttributeNames: map[string]string{"#hash": "hash"},
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":one": &types.AttributeValueMemberN{Value: "1"}, ":zero": &types.AttributeValueMemberN{Value: "0"},
			":no": &types.AttributeValueMemberBOOL{Value: false}, ":now": &types.AttributeValueMemberS{Value: now.UTC().Format(time.RFC3339)},
			":hash": &types.AttributeValueMemberB{Value: hash}, ":program": &types.AttributeValueMemberS{Value: scope.ProgramID},
			":tool": &types.AttributeValueMemberS{Value: scope.Tool},
		},
		ReturnValues: types.ReturnValueAllNew,
	})
	if err != nil {
		return ApprovalToken{}, fmt.Errorf("use token %s: %w", id, err)
	}
	var item tokenItem
	if err := attributevalue.UnmarshalMap(out.Attributes, &item); err != nil {
		return ApprovalToken{}, fmt.Errorf("decode token %s: %w", id, err)
	}
	return convertTokenItem(&item), nil
}
