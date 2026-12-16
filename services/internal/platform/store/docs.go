package store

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

var ErrVersionExists = errors.New("version already stored")

// Docs keeps memos and reports: each version written once, and an index blob per kind.
type Docs struct {
	*Blobs
}

func NewDocs(client NeedAPI, table string) *Docs { return &Docs{Blobs: NewBlobs(client, table)} }

// PutOnce writes a version and fails with ErrVersionExists when it is already stored.
func (d *Docs) PutOnce(ctx context.Context, pk, sk string, body []byte, at time.Time) error {
	raw, err := attributevalue.MarshalMap(blobItem{PK: pk, SK: sk, Body: string(body), At: at})
	if err != nil {
		return fmt.Errorf("encode %s/%s: %w", pk, sk, err)
	}
	_, err = d.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(d.table), Item: raw, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var exists *types.ConditionalCheckFailedException
	if errors.As(err, &exists) {
		return ErrVersionExists
	}
	if err != nil {
		return fmt.Errorf("put %s/%s: %w", pk, sk, err)
	}
	return nil
}
