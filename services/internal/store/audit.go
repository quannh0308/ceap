package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"

	"github.com/quannh0308/ceap/services/internal/audit"
)

// AuditEntry is the short form older callers write: who did what to which target.
type AuditEntry struct {
	ID     string
	Actor  string
	Action string
	Target string
	At     time.Time
}

// Audit stores the trail as AUDIT#<account> / T#<time>#<id>, each item written once; it has no update or delete.
type Audit struct {
	client DynamoAPI
	table  string
	stage  string
}

func NewAudit(client DynamoAPI, table, stage string) *Audit {
	return &Audit{client: client, table: table, stage: stage}
}

func AuditKey(stage string) string { return audit.Key(stage) }

func AuditSortKey(at time.Time, id string) string { return audit.SortKey(at, id) }

// Trail is the audit trail of this stage's account.
func (a *Audit) Trail(now func() time.Time) audit.Trail {
	return audit.Trail{Store: a, Account: a.stage, Now: now}
}

// WriteAuditEntry records a short entry in the trail.
func (a *Audit) WriteAuditEntry(ctx context.Context, e AuditEntry) error {
	kind, _, _ := strings.Cut(e.Target, " ")
	full := audit.Entry{ID: e.ID, At: e.At, Actor: e.Actor, ActorKind: actorKind(e.Actor), Verb: e.Action, Text: e.Action + " " + e.Target,
		Object: audit.Object{Kind: strings.TrimSuffix(kind, ":"), ID: e.Target, Label: e.Target}}
	_, err := a.Trail(func() time.Time { return e.At }).Record(ctx, full)
	return err
}

func actorKind(actor string) string {
	switch actor {
	case "agent":
		return audit.ActorAgent
	case "ceap":
		return audit.ActorCEAP
	}
	return audit.ActorPerson
}

func (a *Audit) PutEntry(ctx context.Context, pk, sk string, body []byte, unit string, at time.Time) error {
	item := map[string]types.AttributeValue{
		"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: sk},
		"body": &types.AttributeValueMemberS{Value: string(body)}, "unit": &types.AttributeValueMemberS{Value: unit},
		"at": &types.AttributeValueMemberS{Value: at.UTC().Format(time.RFC3339Nano)},
	}
	_, err := a.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(a.table), Item: item, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var exists *types.ConditionalCheckFailedException
	if errors.As(err, &exists) {
		return audit.ErrExists
	}
	if err != nil {
		return fmt.Errorf("write audit %s: %w", sk, err)
	}
	return nil
}

func (a *Audit) ListEntries(ctx context.Context, pk, before string, limit int) (bodies [][]byte, last string, err error) {
	in := &dynamodb.QueryInput{
		TableName: aws.String(a.table), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :t)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{":pk": &types.AttributeValueMemberS{Value: pk}, ":t": &types.AttributeValueMemberS{Value: audit.SortPrefix}},
		ScanIndexForward:          aws.Bool(false), Limit: aws.Int32(int32(limit)),
	}
	if before != "" {
		in.ExclusiveStartKey = map[string]types.AttributeValue{"pk": &types.AttributeValueMemberS{Value: pk}, "sk": &types.AttributeValueMemberS{Value: before}}
	}
	out, err := a.client.Query(ctx, in)
	if err != nil {
		return nil, "", fmt.Errorf("list audit: %w", err)
	}
	for _, item := range out.Items {
		bodies = append(bodies, []byte(readString(item, "body")))
	}
	if sk, ok := out.LastEvaluatedKey["sk"].(*types.AttributeValueMemberS); ok {
		last = sk.Value
	}
	return bodies, last, nil
}

func readString(item map[string]types.AttributeValue, name string) string {
	if v, ok := item[name].(*types.AttributeValueMemberS); ok {
		return v.Value
	}
	return ""
}
