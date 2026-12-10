package bus

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
)

const Source = "ceap"

var ErrNotSent = errors.New("event not sent")

type EventsAPI interface {
	PutEvents(ctx context.Context, in *eventbridge.PutEventsInput, opts ...func(*eventbridge.Options)) (*eventbridge.PutEventsOutput, error)
}

type Publisher struct {
	client EventsAPI
	bus    string
}

func NewPublisher(client EventsAPI, bus string) *Publisher {
	return &Publisher{client: client, bus: bus}
}

func (p *Publisher) Publish(ctx context.Context, detailType string, detail any) error {
	body, err := json.Marshal(detail)
	if err != nil {
		return fmt.Errorf("encode %s: %w", detailType, err)
	}
	out, err := p.client.PutEvents(ctx, &eventbridge.PutEventsInput{Entries: []types.PutEventsRequestEntry{{
		Source: aws.String(Source), DetailType: aws.String(detailType), EventBusName: aws.String(p.bus), Detail: aws.String(string(body)),
	}}})
	if err != nil {
		return fmt.Errorf("send %s: %w: %w", detailType, ErrNotSent, err)
	}
	if out.FailedEntryCount > 0 {
		code := ""
		if len(out.Entries) > 0 {
			code = aws.ToString(out.Entries[0].ErrorCode)
		}
		return fmt.Errorf("send %s: %w: %s", detailType, ErrNotSent, code)
	}
	return nil
}
