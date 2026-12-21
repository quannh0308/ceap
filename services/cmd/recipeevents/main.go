package main

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"log/slog"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/events"
	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/recipeevents"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

// Request is one event for one recipe, from the API or a queue message.
type Request struct {
	Family   string             `json:"family"`
	RecipeID string             `json:"recipeId"`
	Event    recipeevents.Event `json:"event"`
}

// Response is what the API reads back: the lane's result, or the error kind it maps to a status.
type Response struct {
	recipeevents.Result
	Error string `json:"error,omitempty"`
	Kind  string `json:"kind,omitempty"`
}

const (
	KindBadEvent = "bad_event"
	KindNotFound = "not_found"
)

type handler struct{ lane *recipeevents.Lane }

func (h handler) one(ctx context.Context, req Request) (Response, error) {
	res, err := h.lane.Handle(ctx, req.Family, req.RecipeID, req.Event)
	switch {
	case errors.Is(err, recipeevents.ErrBadEvent):
		return Response{Error: err.Error(), Kind: KindBadEvent}, nil
	case errors.Is(err, recipeevents.ErrNotFound):
		return Response{Error: err.Error(), Kind: KindNotFound}, nil
	case err != nil:
		return Response{}, err
	}
	return Response{Result: res}, nil
}

// queue answers each message on its own; a message that failed for a reason worth retrying goes back to the queue,
// and one that can never pass is logged and dropped.
func (h handler) queue(ctx context.Context, in events.SQSEvent) (events.SQSEventResponse, error) {
	var out events.SQSEventResponse
	for i := range in.Records {
		m := &in.Records[i]
		var req Request
		if err := json.Unmarshal([]byte(m.Body), &req); err != nil {
			slog.ErrorContext(ctx, "RecipeEventUnreadable", "message", m.MessageId, "error", err)
			continue
		}
		resp, err := h.one(ctx, req)
		if err != nil {
			slog.ErrorContext(ctx, "RecipeEventRetry", "message", m.MessageId, "error", err)
			out.BatchItemFailures = append(out.BatchItemFailures, events.SQSBatchItemFailure{ItemIdentifier: m.MessageId})
		} else if resp.Kind != "" {
			slog.ErrorContext(ctx, "RecipeEventDropped", "message", m.MessageId, "error", resp.Error)
		}
	}
	return out, nil
}

func (h handler) invoke(ctx context.Context, raw json.RawMessage) (any, error) {
	var probe struct {
		Records []json.RawMessage `json:"Records"`
	}
	if err := json.Unmarshal(raw, &probe); err == nil && probe.Records != nil {
		var in events.SQSEvent
		if err := json.Unmarshal(raw, &in); err != nil {
			return nil, err
		}
		return h.queue(ctx, in)
	}
	var req Request
	if err := json.Unmarshal(raw, &req); err != nil {
		return Response{Error: err.Error(), Kind: KindBadEvent}, nil
	}
	return h.one(ctx, req)
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start recipeevents: %v", err)
	}
	db, objects := dynamodb.NewFromConfig(cfg), s3.NewFromConfig(cfg)
	table, bucket := os.Getenv("CEAP_TABLE_NAME"), os.Getenv("CEAP_ARTIFACTS_BUCKET")
	lane := &recipeevents.Lane{
		Recipes: mr.NewStore(db, objects, table, bucket), Seen: recipeevents.DynamoSeen{DB: db, Table: table},
		OptOuts: store.NewOptOuts(db, table), Objects: recipeevents.S3Objects{Client: objects, Bucket: bucket},
		Flows:   recipeevents.ScoreFlow{Client: sfn.NewFromConfig(cfg), Machine: os.Getenv("CEAP_RECIPE_SCORE_MACHINE")},
		Counter: recipeevents.Metrics{Client: cloudwatch.NewFromConfig(cfg)}, Now: time.Now,
	}
	lambda.Start(handler{lane: lane}.invoke)
}
