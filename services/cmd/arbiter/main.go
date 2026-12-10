package main

import (
	"context"
	"log"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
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

func newHandler(deps chooseDeps) func(context.Context, chooseInput) (chooseOutput, error) {
	return func(ctx context.Context, in chooseInput) (chooseOutput, error) {
		return chooseActions(ctx, deps, in)
	}
}

func main() {
	ctx := context.Background()
	cfg, err := config.LoadArbiterConfig(os.Getenv)
	if err != nil {
		log.Fatalf("start arbiter: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start arbiter: %v", err)
	}
	db, athenaClient := dynamodb.NewFromConfig(awsCfg), athena.NewFromConfig(awsCfg)
	gaps := chooser.NewAthenaGapReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext)
	profiles := dataset.NewAthenaProfileReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext)
	deps := chooseDeps{
		runs:     store.NewRuns(db, cfg.TableName),
		programs: store.NewPrograms(db, cfg.TableName),
		gaps:     gaps,
		writer:   chooser.NewProposalWriter(firehose.NewFromConfig(awsCfg), cfg.ActionsStream, dataset.SleepContext),
		files:    chooser.NewProposalFiles(s3.NewFromConfig(awsCfg), cfg.ArtifactsBucket),
		events:   bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		newAutofill: func() autofillEstimator {
			return autofill.NewEstimator(gaps, profiles, cfg.TableCatalog)
		},
		executors: func(context.Context, string) (chooser.ExecutorSet, error) { return chooser.Connected{}, nil },
		now:       time.Now,
	}
	lambda.Start(newHandler(deps))
}
