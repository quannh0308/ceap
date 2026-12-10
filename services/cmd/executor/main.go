package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/bus"
	"github.com/quannh0308/ceap/services/internal/chooser"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/store"
)

func newHandler(deps executeDeps) func(context.Context, executeInput) (autofill.FillSummary, error) {
	return func(ctx context.Context, in executeInput) (autofill.FillSummary, error) {
		return executeKind(ctx, deps, in)
	}
}

func main() {
	ctx := context.Background()
	cfg, err := config.LoadExecutorConfig(os.Getenv)
	if err != nil {
		log.Fatalf("start executor: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start executor: %v", err)
	}
	db, fh := dynamodb.NewFromConfig(awsCfg), firehose.NewFromConfig(awsCfg)
	writer := autofill.NewWriter(
		store.NewActions(db, cfg.TableName),
		chooser.NewProposalWriter(fh, cfg.ResultsStream, dataset.SleepContext),
		chooser.NewProposalWriter(fh, cfg.ActionsStream, dataset.SleepContext),
		bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
	)
	deps := executeDeps{
		runs:     store.NewRuns(db, cfg.TableName),
		programs: store.NewPrograms(db, cfg.TableName),
		files:    chooser.NewProposalFiles(s3.NewFromConfig(awsCfg), cfg.ArtifactsBucket),
		writer:   writer,
		now:      time.Now,
	}
	lambda.Start(newHandler(deps))
}
