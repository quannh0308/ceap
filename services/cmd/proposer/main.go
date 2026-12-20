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

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/understand/story"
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

func newHandler(deps story.ProposeDeps) func(context.Context, event) (result, error) {
	return func(ctx context.Context, e event) (result, error) {
		propose := story.ProposeSchema
		if e.Story {
			propose = story.RefreshStory
		}
		s, err := propose(ctx, deps, e.DatasetID, e.Version)
		if err != nil {
			return result{}, err
		}
		return result{SchemaStatus: string(s.Status), Source: s.Source}, nil
	}
}

func describeApps(c app.Catalog) []string {
	var out []string
	entries := c.Apps()
	for i := range entries {
		m := entries[i].Manifest
		if names := m.TemplateNames(); len(names) > 0 {
			out = append(out, m.App+": "+m.Summary)
		}
	}
	return out
}

func main() {
	obs.Install(os.Stdout)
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
	db := dynamodb.NewFromConfig(awsCfg)
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		log.Fatalf("start proposer: %v", err)
	}
	logger := obs.NewLogger(os.Stdout)
	profiles := dataset.NewAthenaProfileReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext)
	deps := story.ProposeDeps{
		Repo:     store.NewDatasets(db, cfg.TableName),
		Findings: store.NewFindings(db, cfg.TableName),
		Checks:   store.NewChecks(db, cfg.TableName),
		Needs:    store.NewNeeds(db, cfg.TableName),
		Apps:     describeApps(catalog),
		Profiles: profiles,
		Personal: profiles,
		Sampler:  dataset.NewAthenaRowSampler(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Counter:  dataset.NewAthenaRuleCounter(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Labeler:  llm.NewBedrockLabeler(llm.NewGuardedClient(llm.NewMetered(bedrockruntime.NewFromConfig(awsCfg), nil, store.FamilyOf), "proposer", logger), cfg.BedrockModelID),
		Logger:   logger,
		Timeline: store.NewTimeline(db, cfg.TableName),
	}
	lambda.Start(newHandler(deps))
}
