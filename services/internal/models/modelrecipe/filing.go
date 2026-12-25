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

const (
	filingKey = "FILER"
	// MadeHowFiler marks a recipe version CEAP filed by itself from its reading of the data: a proposal with no live
	// pointer that waits for a person to approve it.
	MadeHowFiler = "filer"
	MadeByCEAP   = "CEAP"
)

// Refusal is one recipe the filer built but did not store, with the save check's reason in words.
type Refusal struct {
	RecipeID string `json:"recipeId" dynamodbav:"recipeId"`
	Title    string `json:"title" dynamodbav:"title"`
	Reason   string `json:"reason" dynamodbav:"reason"`
}

// Filing is the filer's record of one family: who holds it and until when, the data versions it read, and what it
// filed and refused. A finished filing of the same data versions is never redone.
type Filing struct {
	Owner      string    `json:"owner" dynamodbav:"owner"`
	LeaseUntil int64     `json:"leaseUntil" dynamodbav:"leaseUntil"`
	Versions   string    `json:"versions" dynamodbav:"versions"`
	Done       bool      `json:"done" dynamodbav:"done"`
	At         time.Time `json:"at" dynamodbav:"at"`
	Filed      []string  `json:"filed" dynamodbav:"filed"`
	Refused    []Refusal `json:"refused" dynamodbav:"refused"`
}

// ClaimFiling takes the family for one filer run. It succeeds only when no filing exists, the last one read other data
// versions and is finished, or an unfinished one's lease ran out; so two runs that overlap never file one family twice.
func (s *Store) ClaimFiling(ctx context.Context, family, owner, versions string, now time.Time, lease time.Duration) (bool, error) {
	f := Filing{Owner: owner, LeaseUntil: now.Add(lease).Unix(), Versions: versions, At: now.UTC(), Filed: []string{}, Refused: []Refusal{}}
	item, err := attributevalue.MarshalMap(f)
	if err != nil {
		return false, err
	}
	item["pk"], item["sk"] = &types.AttributeValueMemberS{Value: familyPrefix + family}, &types.AttributeValueMemberS{Value: filingKey}
	vals, err := attributevalue.MarshalMap(map[string]any{":now": now.Unix(), ":v": versions, ":t": true})
	if err != nil {
		return false, err
	}
	_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item,
		ConditionExpression:       aws.String("attribute_not_exists(sk) OR (done = :t AND versions <> :v) OR (done <> :t AND leaseUntil < :now)"),
		ExpressionAttributeValues: vals})
	var taken *types.ConditionalCheckFailedException
	if errors.As(err, &taken) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("claim the filing of %s: %w", family, err)
	}
	return true, nil
}

// FinishFiling records what the run filed and refused; only the run that holds the claim may finish it.
func (s *Store) FinishFiling(ctx context.Context, family string, f Filing) error {
	f.Done = true
	if f.Filed == nil {
		f.Filed = []string{}
	}
	if f.Refused == nil {
		f.Refused = []Refusal{}
	}
	item, err := attributevalue.MarshalMap(f)
	if err != nil {
		return err
	}
	item["pk"], item["sk"] = &types.AttributeValueMemberS{Value: familyPrefix + family}, &types.AttributeValueMemberS{Value: filingKey}
	_, err = s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: item, ConditionExpression: aws.String("#o = :o"),
		ExpressionAttributeNames: map[string]string{"#o": "owner"}, ExpressionAttributeValues: map[string]types.AttributeValue{":o": &types.AttributeValueMemberS{Value: f.Owner}}})
	var lost *types.ConditionalCheckFailedException
	if errors.As(err, &lost) {
		return fmt.Errorf("finish the filing of %s: another run holds it", family)
	}
	if err != nil {
		return fmt.Errorf("finish the filing of %s: %w", family, err)
	}
	return nil
}

// GetFiling reads the filer's record of a family, or ErrNotFound when the filer never took it.
func (s *Store) GetFiling(ctx context.Context, family string) (Filing, error) {
	var f Filing
	err := s.get(ctx, familyPrefix+family, filingKey, &f)
	return f, err
}
