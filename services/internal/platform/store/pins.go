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

	"github.com/quannh0308/ceap/services/internal/prove/pin"
)

// Pins stores each pin once, as PIN#<id> / V#1, refusing a second write of the same id.
type Pins struct {
	blobs *Blobs
}

func NewPins(client NeedAPI, table string) *Pins { return &Pins{blobs: NewBlobs(client, table)} }

func (s *Pins) PutPin(ctx context.Context, id string, body []byte, at time.Time) error {
	raw, err := attributevalue.MarshalMap(blobItem{PK: pin.Prefix + id, SK: pin.SortKey, Body: string(body), At: at})
	if err != nil {
		return fmt.Errorf("encode pin %s: %w", id, err)
	}
	_, err = s.blobs.client.PutItem(ctx, &dynamodb.PutItemInput{TableName: aws.String(s.blobs.table), Item: raw, ConditionExpression: aws.String("attribute_not_exists(pk)")})
	var exists *types.ConditionalCheckFailedException
	if errors.As(err, &exists) {
		return pin.ErrExists
	}
	if err != nil {
		return fmt.Errorf("put pin %s: %w", id, err)
	}
	return nil
}

func (s *Pins) GetPin(ctx context.Context, id string) (body []byte, found bool, err error) {
	return s.blobs.GetBlob(ctx, pin.Prefix+id, pin.SortKey)
}
