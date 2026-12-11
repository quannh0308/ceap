package store

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
)

type AuditEntry struct {
	ID     string    `dynamodbav:"id"`
	Actor  string    `dynamodbav:"actor"`
	Action string    `dynamodbav:"action"`
	Target string    `dynamodbav:"target"`
	At     time.Time `dynamodbav:"at"`
}

type Audit struct {
	client DynamoAPI
	table  string
	stage  string
}

func NewAudit(client DynamoAPI, table, stage string) *Audit {
	return &Audit{client: client, table: table, stage: stage}
}

func AuditKey(stage string) string { return "AUDIT#" + stage }

func AuditSortKey(at time.Time, id string) string {
	return "AT#" + at.UTC().Format(time.RFC3339Nano) + "#" + id
}

func (a *Audit) WriteAuditEntry(ctx context.Context, e AuditEntry) error {
	e.At = e.At.UTC()
	item, err := attributevalue.MarshalMap(e)
	if err != nil {
		return fmt.Errorf("encode audit %s: %w", e.Action, err)
	}
	item["pk"], _ = attributevalue.Marshal(AuditKey(a.stage))
	item["sk"], _ = attributevalue.Marshal(AuditSortKey(e.At, e.ID))
	if _, err := a.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(a.table), Item: item}); err != nil {
		return fmt.Errorf("write audit %s %s: %w", e.Action, e.Target, err)
	}
	return nil
}
