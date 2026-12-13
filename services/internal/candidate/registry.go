package candidate

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

const (
	championPrefix = "CHAMPION#"
	setPrefix      = "SET#"
)

var ErrNotFound = errors.New("candidate_not_found")

type DynamoClient interface {
	Query(ctx context.Context, in *dynamodb.QueryInput, opts ...func(*dynamodb.Options)) (*dynamodb.QueryOutput, error)
	PutItem(ctx context.Context, in *dynamodb.PutItemInput, opts ...func(*dynamodb.Options)) (*dynamodb.PutItemOutput, error)
}

type EvalSet struct {
	ID       string `json:"id" dynamodbav:"setId"`
	Rows     int    `json:"rows" dynamodbav:"rows"`
	Truth    string `json:"truth" dynamodbav:"truth"`
	FrozenAt string `json:"frozenAt" dynamodbav:"frozenAt"`
}

type Board struct {
	Candidates []Candidate
	Champions  map[string]string
	Sets       []EvalSet
	Drift      *Drift
}

type Registry struct {
	db    DynamoClient
	table string
}

func NewRegistry(db DynamoClient, table string) *Registry { return &Registry{db: db, table: table} }

func Key(program string) string { return "CANDIDATE#" + program }

func SortKey(kind, id string) string { return kind + "#" + id }

type header struct {
	SK       string `dynamodbav:"sk"`
	Champion string `dynamodbav:"candidate"`
}

func (r *Registry) put(ctx context.Context, av any, cond *string) error {
	m, err := attributevalue.MarshalMap(av)
	if err != nil {
		return err
	}
	_, err = r.db.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(r.table), Item: m, ConditionExpression: cond})
	return err
}

func (r *Registry) PutCandidate(ctx context.Context, c Candidate) error {
	it := struct {
		PK string `dynamodbav:"pk"`
		SK string `dynamodbav:"sk"`
		Candidate
	}{Key(c.Program), SortKey(c.Kind, c.ID), c}
	if err := r.put(ctx, it, nil); err != nil {
		return fmt.Errorf("put candidate %s of %s: %w", c.ID, c.Program, err)
	}
	return nil
}

func (r *Registry) FreezeSet(ctx context.Context, program string, s EvalSet) (bool, error) {
	it := struct {
		PK string `dynamodbav:"pk"`
		SK string `dynamodbav:"sk"`
		EvalSet
	}{Key(program), setPrefix + s.ID, s}
	err := r.put(ctx, it, aws.String("attribute_not_exists(pk)"))
	var cond *types.ConditionalCheckFailedException
	if errors.As(err, &cond) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("freeze evaluation set %s: %w", s.ID, err)
	}
	return true, nil
}

func (r *Registry) SetChampion(ctx context.Context, program, kind, id, at string) error {
	it := struct {
		PK         string `dynamodbav:"pk"`
		SK         string `dynamodbav:"sk"`
		Champion   string `dynamodbav:"candidate"`
		PromotedAt string `dynamodbav:"promotedAt"`
	}{Key(program), championPrefix + kind, id, at}
	if err := r.put(ctx, it, nil); err != nil {
		return fmt.Errorf("set champion %s of %s: %w", id, program, err)
	}
	return nil
}

func (r *Registry) ReadBoard(ctx context.Context, program string) (Board, error) {
	b, err := r.readItems(ctx, program)
	if err != nil {
		return b, err
	}
	b.Drift, err = r.ReadDrift(ctx, program)
	return b, err
}

func (r *Registry) readItems(ctx context.Context, program string) (Board, error) {
	b := Board{Champions: map[string]string{}}
	in := &dynamodb.QueryInput{
		TableName: aws.String(r.table), KeyConditionExpression: aws.String("pk = :pk"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: Key(program)}},
	}
	for {
		out, err := r.db.Query(ctx, in)
		if err != nil {
			return b, fmt.Errorf("read candidates of %s: %w", program, err)
		}
		if err := b.add(out.Items); err != nil {
			return b, fmt.Errorf("read candidates of %s: %w", program, err)
		}
		if out.LastEvaluatedKey == nil {
			return b, nil
		}
		in.ExclusiveStartKey = out.LastEvaluatedKey
	}
}

func (b *Board) add(items []map[string]types.AttributeValue) error {
	for _, m := range items {
		if err := b.addOne(m); err != nil {
			return err
		}
	}
	return nil
}

func (b *Board) addOne(m map[string]types.AttributeValue) error {
	var h header
	if err := attributevalue.UnmarshalMap(m, &h); err != nil {
		return err
	}
	switch {
	case strings.HasPrefix(h.SK, championPrefix):
		b.Champions[strings.TrimPrefix(h.SK, championPrefix)] = h.Champion
		return nil
	case strings.HasPrefix(h.SK, setPrefix):
		var s EvalSet
		err := attributevalue.UnmarshalMap(m, &s)
		b.Sets = append(b.Sets, s)
		return err
	}
	var c Candidate
	err := attributevalue.UnmarshalMap(m, &c)
	b.Candidates = append(b.Candidates, c)
	return err
}

func (b Board) Find(id string) (Candidate, error) {
	for i := range b.Candidates {
		if b.Candidates[i].ID == id {
			return b.Candidates[i], nil
		}
	}
	return Candidate{}, ErrNotFound
}

func (b Board) ChampionOf(kind string) *Candidate {
	c, err := b.Find(b.Champions[kind])
	if err != nil {
		return nil
	}
	return &c
}
