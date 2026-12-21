// Package recipelists keeps the dated target lists of the model recipes: one item per score run with its counts,
// send state and measure, and the S3 keys of the list, the delivered list and the failed list. Pages read counts only.
package recipelists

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
	listsPrefix = "TARGETS#"
	listPrefix  = "LIST#"
	MaxLists    = 100
)

var ErrNotFound = errors.New("no such target list")

type DynamoAPI interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
	GetItem(ctx context.Context, in *dynamodb.GetItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.GetItemOutput, error)
	UpdateItem(ctx context.Context, in *dynamodb.UpdateItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.UpdateItemOutput, error)
}

// List is one dated target list of a recipe.
type List struct {
	RecipeID      string    `dynamodbav:"recipeId"`
	ListDate      string    `dynamodbav:"listDate"`
	RunID         string    `dynamodbav:"runId"`
	RecipeVersion int       `dynamodbav:"recipeVersion"`
	ModelVersion  int       `dynamodbav:"modelVersion"`
	Trigger       string    `dynamodbav:"trigger"`
	UnitKind      string    `dynamodbav:"unitKind"`
	Practice      bool      `dynamodbav:"practice"`
	Treated       int       `dynamodbav:"treated"`
	Holdout       int       `dynamodbav:"holdout"`
	Sent          int       `dynamodbav:"sent"`
	Deferred      int       `dynamodbav:"deferred"`
	Failed        int       `dynamodbav:"failed"`
	Dropped       int       `dynamodbav:"dropped"`
	SendState     string    `dynamodbav:"sendState"`
	ListKey       string    `dynamodbav:"listKey"`
	DeliveredKey  string    `dynamodbav:"deliveredKey,omitempty"`
	FailedKey     string    `dynamodbav:"failedKey,omitempty"`
	WindowDays    int       `dynamodbav:"windowDays,omitempty"`
	Measure       string    `dynamodbav:"measure,omitempty"`
	MeasuredAt    string    `dynamodbav:"measuredAt,omitempty"`
	WrittenAt     time.Time `dynamodbav:"writtenAt"`
	LakeJob       string    `dynamodbav:"lakeJob,omitempty"`
	LakeTable     string    `dynamodbav:"lakeTable,omitempty"`
	LakeAt        string    `dynamodbav:"lakeAt,omitempty"`
	LakeTreated   int       `dynamodbav:"lakeTreated,omitempty"`
	LakeHoldout   int       `dynamodbav:"lakeHoldout,omitempty"`
	LakeSent      int       `dynamodbav:"lakeSent,omitempty"`
}

// Counts are the list's treated, holdout and sent counts as the lake table holds them once the lists job wrote it,
// else as the send block counted them.
func (l List) Counts() (treated, holdout, sent int, inLake bool) {
	if l.LakeAt != "" {
		return l.LakeTreated, l.LakeHoldout, l.LakeSent, true
	}
	return l.Treated, l.Holdout, l.Sent, false
}

type item struct {
	PK string `dynamodbav:"pk"`
	SK string `dynamodbav:"sk"`
	List
}

type Store struct {
	db    DynamoAPI
	table string
}

func New(db DynamoAPI, table string) *Store { return &Store{db: db, table: table} }

func listKey(l List) (pk, sk string) {
	return listsPrefix + l.RecipeID, fmt.Sprintf("%s%s#%s", listPrefix, l.ListDate, l.RunID)
}

// Put writes or replaces one list item; a resumed run writes the list of the run it resumed.
func (s *Store) Put(ctx context.Context, l List) error {
	pk, sk := listKey(l)
	av, err := attributevalue.MarshalMap(item{PK: pk, SK: sk, List: l})
	if err != nil {
		return fmt.Errorf("encode list %s: %w", sk, err)
	}
	if _, err := s.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.table), Item: av}); err != nil {
		return fmt.Errorf("store list %s of %s: %w", sk, l.RecipeID, err)
	}
	return nil
}

// SetMeasure writes the measure's words on a list and leaves the rest of the item, the lake counts included.
func (s *Store) SetMeasure(ctx context.Context, recipeID, listDate, runID, words, at string) error {
	pk, sk := listKey(List{RecipeID: recipeID, ListDate: listDate, RunID: runID})
	_, err := s.db.UpdateItem(ctx, &dynamodb.UpdateItemInput{TableName: aws.String(s.table),
		Key:              map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}},
		UpdateExpression: aws.String("SET measure = :m, measuredAt = :a"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":m": &types.AttributeValueMemberS{Value: words},
			":a": &types.AttributeValueMemberS{Value: at}}})
	if err != nil {
		return fmt.Errorf("note the measure on list %s: %w", sk, err)
	}
	return nil
}

func (s *Store) Get(ctx context.Context, recipeID, listDate, runID string) (List, error) {
	pk, sk := listKey(List{RecipeID: recipeID, ListDate: listDate, RunID: runID})
	out, err := s.db.GetItem(ctx, &dynamodb.GetItemInput{TableName: aws.String(s.table), Key: map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk}}})
	if err != nil {
		return List{}, fmt.Errorf("read list %s: %w", sk, err)
	}
	if out.Item == nil {
		return List{}, ErrNotFound
	}
	var it item
	return it.List, attributevalue.UnmarshalMap(out.Item, &it)
}

// Lists are a recipe's lists, newest first, at most MaxLists.
func (s *Store) Lists(ctx context.Context, recipeID string) ([]List, error) {
	out, err := s.db.Query(ctx, &dynamodb.QueryInput{TableName: aws.String(s.table), KeyConditionExpression: aws.String("pk = :p AND begins_with(sk, :s)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":p": &types.AttributeValueMemberS{Value: listsPrefix + recipeID},
			":s": &types.AttributeValueMemberS{Value: listPrefix}}, ScanIndexForward: aws.Bool(false), Limit: aws.Int32(MaxLists)})
	if err != nil {
		return nil, fmt.Errorf("list the target lists of %s: %w", recipeID, err)
	}
	lists := make([]List, 0, len(out.Items))
	for _, av := range out.Items {
		var it item
		if err := attributevalue.UnmarshalMap(av, &it); err != nil {
			return nil, fmt.Errorf("read a target list of %s: %w", recipeID, err)
		}
		lists = append(lists, it.List)
	}
	return lists, nil
}
