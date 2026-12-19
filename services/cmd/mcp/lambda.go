package main

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/bus"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/mcp"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

type actionDetails struct {
	*store.Actions
	*store.Results
}

func runLambda(ctx context.Context, log *slog.Logger) error {
	cfg, err := config.LoadConfig(os.Getenv)
	if err != nil {
		return fmt.Errorf("start mcp: %w", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		return fmt.Errorf("start mcp: %w", err)
	}
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		return fmt.Errorf("start mcp: %w", err)
	}
	db := dynamodb.NewFromConfig(awsCfg)
	srv := buildServer(cfg, buildRunDeps(awsCfg, cfg, catalog), store.NewOrgs(db, cfg.TableName), log)
	lambda.StartWithOptions(httpadapter.NewV2(newHTTPHandler(srv)).ProxyWithContext, lambda.WithContext(ctx))
	return nil
}

// buildServer is the MCP server as the Lambda builds it: every tool calls the guarded API server.
func buildServer(cfg config.Config, deps api.Deps, orgs api.OrgRecords, log *slog.Logger) *sdk.Server {
	g := api.StageGuard(cfg, deps, orgs)
	return mcp.NewServer(g, buildTools(deps, g.RunApprovers()), cfg.Version, log)
}

func newHTTPHandler(srv *sdk.Server) http.Handler {
	return sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv },
		&sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
}

func buildTools(deps api.Deps, approvers api.ApproverCheck) []mcp.Tool {
	tools := append([]mcp.Tool{}, mcp.Tools...)
	return append(tools, mcp.WriteTools(mcp.WriteDeps{Tokens: deps.Tokens, Approvers: approvers})...)
}

func buildRunDeps(awsCfg aws.Config, cfg config.Config, catalog app.Catalog) api.Deps {
	db, athenaClient := dynamodb.NewFromConfig(awsCfg), athena.NewFromConfig(awsCfg)
	datasets, executors := store.NewDatasets(db, cfg.TableName), store.NewExecutors(db, cfg.TableName)
	runs := store.NewRuns(db, cfg.TableName)
	orgs := store.NewOrgManager(db, cfg.TableName, cfg.Stage)
	return api.Deps{
		Apps: catalog, AppRegistry: store.NewApps(db, cfg.TableName, cfg.Stage),
		Ask:    ask.ConnectDeps{Configs: executors},
		Tokens: &api.DynamoTokens{Client: db, Table: cfg.TableName}, Approvers: api.ExecutorApprovers{Configs: executors},
		Datasets:        datasets,
		Profiles:        dataset.NewAthenaProfileReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Sampler:         dataset.NewAthenaRowSampler(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Programs:        store.NewPrograms(db, cfg.TableName),
		Needs:           store.NewNeeds(db, cfg.TableName),
		Templates:       catalog.TemplateFS(),
		Drafter:         llm.NewBedrockDrafter(llm.NewGuardedClient(llm.NewMetered(bedrockruntime.NewFromConfig(awsCfg), nil, store.FamilyOf), "drafter", slog.Default()), cfg.BedrockModelID),
		DatasetVersions: datasets,
		Runs:            runs,
		Starter:         gap.NewStepFunctionsStarter(sfn.NewFromConfig(awsCfg), cfg.RunMachine),
		Events:          bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		Counts:          store.NewActions(db, cfg.TableName), Catalog: store.NewCatalog(db, cfg.TableName),
		Org:       orgs,
		Limits:    &org.Limiter{Resolver: orgs.Resolver, Budgets: store.NewOrgs(db, cfg.TableName), Now: time.Now, NewID: gap.NewRunID, StageGlueUSD: org.ReadStageGlueUSD(os.Getenv)},
		Questions: business.JSONStore{Raw: store.NewQuestions(db, cfg.TableName)}, Groups: store.NewGroups(db, cfg.TableName), PackChoices: store.NewPacks(db, cfg.TableName),
		Home:          api.HomeDeps{Blobs: store.NewBlobs(db, cfg.TableName)},
		Models:        api.ModelDeps{Registry: registry.NewRegistry(db, cfg.TableName)},
		FreeAsk:       api.NewFreeAskDeps(awsCfg, cfg, os.Getenv, nil),
		ActionDetails: actionDetails{Actions: store.NewActions(db, cfg.TableName), Results: store.NewResults(db, cfg.TableName)},
		Readouts: api.ReadoutDeps{
			Queries: readout.NewAthenaRunner(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
			Extras: readout.ExtrasReader{
				Runs: runs, Configs: executors,
				Objects: s3.NewFromConfig(awsCfg), Bucket: cfg.ArtifactsBucket,
			},
		},
	}
}
