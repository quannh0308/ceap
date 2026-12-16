package app

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
)

type SQSAPI interface {
	SendMessage(ctx context.Context, in *sqs.SendMessageInput, opts ...func(*sqs.Options)) (*sqs.SendMessageOutput, error)
}

type SQSQueue struct {
	API SQSAPI
	URL string
}

func (q SQSQueue) SendWork(ctx context.Context, item WorkItem) error {
	body, err := json.Marshal(item)
	if err != nil {
		return fmt.Errorf("encode work item %s: %w", item.RunID, err)
	}
	if _, err := q.API.SendMessage(ctx, &sqs.SendMessageInput{QueueUrl: aws.String(q.URL), MessageBody: aws.String(string(body))}); err != nil {
		return fmt.Errorf("send work item %s: %w", item.RunID, err)
	}
	return nil
}
