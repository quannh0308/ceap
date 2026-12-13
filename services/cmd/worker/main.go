package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/app"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/executor/ask"
	"github.com/quannh0308/ceap/services/internal/gap"
	"github.com/quannh0308/ceap/services/internal/obs"
	"github.com/quannh0308/ceap/services/internal/store"
)

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	cfg, err := config.LoadWorkerConfig(os.Getenv)
	if err != nil {
		log.Fatalf("start worker: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start worker: %v", err)
	}
	db := dynamodb.NewFromConfig(awsCfg)
	datasets := store.NewDatasets(db, cfg.TableName)
	deps := app.WorkDeps{
		Connector: app.ConnectorDeps{
			Connectors: store.NewConnectors(db, cfg.TableName), Datasets: datasets, Versions: datasets,
			Presigner: dataset.NewS3Presigner(s3.NewPresignClient(s3.NewFromConfig(awsCfg)), cfg.LandingBucket),
			Invoker:   app.Caller{Lambda: lambdasvc.NewFromConfig(awsCfg)}, Keys: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)},
			Stage: cfg.Stage, NewRunID: gap.NewRunID,
		},
		Runs: store.NewConnectorRuns(db, cfg.TableName),
	}
	lambda.Start(handleRecords(deps, cfg.WorkerMode == modeDeadLetter, nowUTC))
}
