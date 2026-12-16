package main

import (
	"context"
	"errors"
	"log"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/executor/enrich"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/bus"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func newHandler(deps chooseDeps, arb arbitrateDeps) func(context.Context, chooseInput) (any, error) {
	return func(ctx context.Context, in chooseInput) (any, error) {
		if in.Step == StepArbitrate {
			return arbitrateRun(ctx, arb, in)
		}
		return chooseActions(ctx, deps, in)
	}
}

func readConnected(executors executorReader) func(context.Context, string) (chooser.ExecutorSet, error) {
	return func(ctx context.Context, programID string) (chooser.ExecutorSet, error) {
		cfg, err := executors.GetExecutorConfig(ctx, programID, ask.Kind)
		if errors.Is(err, store.ErrExecutorNotConnected) {
			return chooser.Connected{}, nil
		}
		if err != nil {
			return nil, err
		}
		enabled := map[string]bool{}
		for name, c := range cfg.Channels {
			enabled[name] = c.Enabled
		}
		return chooser.Connected{AskChannels: enabled}, nil
	}
}

func buildArbitrateDeps(ctx context.Context, awsCfg aws.Config, cfg config.Config, base chooseDeps, rows ask.QueryRunner) arbitrateDeps {
	db := dynamodb.NewFromConfig(awsCfg)
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	key, err := secrets.GetSecret(ctx, cfg.AnswerKeySecret)
	if err != nil {
		log.Fatalf("start arbiter: %v", err)
	}
	files := chooser.NewProposalFiles(s3.NewFromConfig(awsCfg), cfg.ArtifactsBucket)
	return arbitrateDeps{
		runs: base.runs, programs: base.programs, executors: store.NewExecutors(db, cfg.TableName),
		files: files, batches: files, batchSize: cfg.BatchSize, share: cfg.ChannelShare, limits: readChannelLimits(loadAppCatalog()),
		contacts: &ask.AthenaContacts{Rows: rows, Catalog: cfg.TableCatalog},
		optOuts:  store.NewOptOuts(db, cfg.TableName), budgets: arbiter.NewDynamoBudgets(db, cfg.TableName),
		actions: store.NewActions(db, cfg.TableName), events: base.events,
		personKey: func(address string) string { return ask.PersonKey(key, address) },
		rules:     buildUnitRules(db, cfg.TableName),
		now:       time.Now,
	}
}

func buildUnitRules(db *dynamodb.Client, table string) unitRules {
	orgs := store.NewOrgs(db, table)
	return unitRules{owners: orgs, limiter: &org.Limiter{Resolver: org.NewResolver(orgs, time.Now), Budgets: orgs, Now: time.Now}}
}

func loadAppCatalog() app.Catalog {
	c, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		log.Fatalf("start arbiter: %v", err)
	}
	return c
}

func buildEnrich(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, rows enrich.Querier, profiles dataset.ProfileReader) func(program.Spec) enrichEstimator {
	catalog := loadAppCatalog()
	rules := buildUnitRules(db, cfg.TableName)
	deps := enrich.Deps{
		Rows: rows, Profiles: profiles, Datasets: store.NewDatasets(db, cfg.TableName), Spend: unitSpend{SpendStore: store.NewSpend(db, cfg.TableName), rules: rules},
		Limit: rules.checkAI,
		Apps: enrich.AppDeps{
			Installs: store.NewApps(db, cfg.TableName, cfg.Stage), Secrets: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)},
			Invoker: app.Caller{Lambda: awslambda.NewFromConfig(awsCfg)}, Stage: cfg.Stage, Sleep: dataset.SleepContext,
		},
		Costs: catalog.FindCostPerCall, Catalog: cfg.TableCatalog, Now: time.Now,
	}
	return func(spec program.Spec) enrichEstimator { return enrich.NewEstimator(deps, spec) }
}

func main() {
	obs.Install(os.Stdout)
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
		executors:   readConnected(store.NewExecutors(db, cfg.TableName)),
		newEnrich:   buildEnrich(awsCfg, cfg, db, gaps, profiles),
		fixAttempts: store.NewFixes(db, cfg.TableName),
		now:         time.Now,
		candidates:  candidate.NewRegistry(db, cfg.TableName),
	}
	lambda.Start(newHandler(deps, buildArbitrateDeps(ctx, awsCfg, cfg, deps, gaps)))
}
