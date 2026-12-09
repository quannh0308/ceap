package main

import (
	"context"
	"log"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/quannh0308/ceap/programs"
	"github.com/quannh0308/ceap/services/internal/api"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/llm"
	"github.com/quannh0308/ceap/services/internal/store"
)

func main() {
	ctx := context.Background()
	cfg, err := config.LoadConfig(os.Getenv)
	if err != nil {
		log.Fatalf("start api: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start api: %v", err)
	}
	db, athenaClient := dynamodb.NewFromConfig(awsCfg), athena.NewFromConfig(awsCfg)
	deps := api.Deps{
		Datasets:  store.NewDatasets(db, cfg.TableName),
		Presigner: dataset.NewS3Presigner(s3.NewPresignClient(s3.NewFromConfig(awsCfg)), cfg.LandingBucket),
		Profiles:  dataset.NewAthenaProfileReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Sampler:   dataset.NewAthenaRowSampler(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Programs:  store.NewPrograms(db, cfg.TableName),
		Templates: programs.Templates,
		Drafter:   llm.NewBedrockDrafter(bedrockruntime.NewFromConfig(awsCfg), cfg.BedrockModelID),
	}
	lambda.Start(httpadapter.NewV2(api.NewHandler(cfg, deps)).ProxyWithContext)
}
