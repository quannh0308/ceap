package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/enrich"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func buildIndexer(awsCfg aws.Config, cfg config.Config, datasets *store.Datasets, c app.ConnectorDeps) enrich.Indexer {
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		log.Fatalf("start worker: %v", err)
	}
	client := athena.NewFromConfig(awsCfg)
	return enrich.Indexer{
		Rows: chooser.NewAthenaGapReader(client, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext), Datasets: datasets,
		Profiles: dataset.NewAthenaProfileReader(client, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Apps:     enrich.AppDeps{Secrets: c.Keys, Invoker: c.Invoker, Stage: cfg.Stage, Sleep: dataset.SleepContext}, Catalog: cfg.TableCatalog,
		Kinds: func(appID, name string) string {
			e, err := catalog.FindApp(appID)
			if err != nil {
				return ""
			}
			cn, _ := e.Manifest.FindConnector(name)
			return cn.Kind
		},
	}
}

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
	if cfg.Workgroup != "" && cfg.TableCatalog != "" {
		deps.Connector.Indexer = buildIndexer(awsCfg, cfg, datasets, deps.Connector)
	}
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		log.Fatalf("start worker: %v", err)
	}
	if runner := buildLogRunner(awsCfg, db, cfg.TableName, os.Getenv("CEAP_LOGRUN_STATE_MACHINE"), datasets, catalog); runner != nil {
		deps.Connector.Logs = runner
	}
	lambda.Start(handleRecords(deps, cfg.WorkerMode == modeDeadLetter, nowUTC))
}
