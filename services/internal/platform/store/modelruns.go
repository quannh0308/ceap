package store

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/feature/dynamodb/attributevalue"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb/types"
)

// ModelRunPrefix keys the finder run records the finder jobs write (jobs/src/ceap_jobs/find/common.py RUN_PREFIX).
const ModelRunPrefix = "MODELRUN#"

// ListModelRuns reads the bodies of the finder run records of one dataset version, oldest first.
func (s *Blobs) ListModelRuns(ctx context.Context, dataset string, version int) ([]json.RawMessage, error) {
	in := &dynamodb.QueryInput{TableName: aws.String(s.table), KeyConditionExpression: aws.String("pk = :pk AND begins_with(sk, :sk)"),
		ExpressionAttributeValues: map[string]types.AttributeValue{
			":pk": &types.AttributeValueMemberS{Value: ModelRunPrefix + dataset},
			":sk": &types.AttributeValueMemberS{Value: fmt.Sprintf("VERSION#%06d#", version)},
		}}
	var out []json.RawMessage
	for {
		page, err := s.client.Query(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("list the model runs of %s v%d: %w", dataset, version, err)
		}
		for _, raw := range page.Items {
			var item struct {
				Body string `dynamodbav:"body"`
			}
			if err := attributevalue.UnmarshalMap(raw, &item); err == nil && item.Body != "" {
				out = append(out, json.RawMessage(item.Body))
			}
		}
		if len(page.LastEvaluatedKey) == 0 {
			return out, nil
		}
		in.ExclusiveStartKey = page.LastEvaluatedKey
	}
}
