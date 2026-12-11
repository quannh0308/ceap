package main

import (
	"context"
	"log"
	"log/slog"
	"os"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"

	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/dataset"
	"github.com/quannh0308/ceap/services/internal/llm"
	"github.com/quannh0308/ceap/services/internal/store"
)

type event struct {
	DatasetID string `json:"datasetId"`
	Version   int    `json:"version"`
	Story     bool   `json:"refreshStory"`
}

type result struct {
	SchemaStatus string `json:"schemaStatus"`
	Source       string `json:"source"`
}

func newHandler(deps dataset.ProposeDeps) func(context.Context, event) (result, error) {
	return func(ctx context.Context, e event) (result, error) {
		propose := dataset.ProposeSchema
		if e.Story {
			propose = dataset.RefreshStory
		}
		s, err := propose(ctx, deps, e.DatasetID, e.Version)
		if err != nil {
			return result{}, err
		}
		return result{SchemaStatus: string(s.Status), Source: s.Source}, nil
	}
}

func main() {
	ctx := context.Background()
	cfg, err := config.LoadProposerConfig(os.Getenv)
	if err != nil {
		log.Fatalf("start proposer: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start proposer: %v", err)
	}
	athenaClient := athena.NewFromConfig(awsCfg)
	deps := dataset.ProposeDeps{
		Repo:     store.NewDatasets(dynamodb.NewFromConfig(awsCfg), cfg.TableName),
		Profiles: dataset.NewAthenaProfileReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Sampler:  dataset.NewAthenaRowSampler(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Labeler:  llm.NewBedrockLabeler(bedrockruntime.NewFromConfig(awsCfg), cfg.BedrockModelID),
		Logger:   slog.New(slog.NewJSONHandler(os.Stdout, nil)),
	}
	lambda.Start(newHandler(deps))
}
