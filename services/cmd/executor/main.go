package main

import (
	"context"
	"log"
	"math/rand/v2"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sts"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/appcall"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/act/executor/handoff"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/bus"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func newHandler(deps executeDeps) func(context.Context, executeInput) (any, error) {
	return func(ctx context.Context, in executeInput) (any, error) {
		return executeKind(ctx, deps, in)
	}
}

func buildAskDeps(ctx context.Context, awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, writer *autofill.Writer) ask.Deps {
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	key, err := secrets.GetSecret(ctx, cfg.AnswerKeySecret)
	if err != nil {
		log.Fatalf("start executor: %v", err)
	}
	athenaClient := athena.NewFromConfig(awsCfg)
	rows := chooser.NewAthenaGapReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext)
	channels := &ask.Channels{
		SES: sesv2.NewFromConfig(awsCfg), SNS: sns.NewFromConfig(awsCfg), HTTP: &http.Client{Timeout: ask.WebhookTimeout},
		ConfigSet: cfg.ConfigSet, Now: time.Now,
	}
	return ask.Deps{
		Sender: channels, Actions: store.NewActions(db, cfg.TableName), Records: writer, Secrets: secrets, Stage: cfg.Stage,
		Contacts: &ask.AthenaContacts{Rows: rows, Catalog: cfg.TableCatalog, Personal: buildPersonalValues(awsCfg, cfg), Raw: true},
		Events:   bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		Links:    ask.NewLinkBuilder(cfg.APIURL, key, time.Now),
		Sleep:    dataset.SleepContext, Jitter: addJitter, Now: time.Now,
	}
}

func buildPersonalValues(awsCfg aws.Config, cfg config.Config) ask.PersonalValues {
	if cfg.PersonalReadRole == "" {
		return nil
	}
	return &ask.TaggedPersonal{
		STS: sts.NewFromConfig(awsCfg), RoleARN: cfg.PersonalReadRole, Catalog: cfg.PersonalCatalog,
		Runner: func(creds aws.CredentialsProvider, datasetID string) ask.QueryRunner {
			client := athena.NewFromConfig(awsCfg, func(o *athena.Options) { o.Credentials = creds })
			location := "s3://" + cfg.ArtifactsBucket + "/" + ask.PersonalResultsPrefix + datasetID + "/"
			return chooser.NewAthenaGapReader(client, cfg.PersonalWorkgroup, cfg.PersonalCatalog, dataset.SleepContext).WithResults(location, cfg.KeyID)
		},
	}
}

func buildHoldDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) hold.Deps {
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	executors := store.NewExecutors(db, cfg.TableName)
	return hold.Deps{
		Actions: store.NewActions(db, cfg.TableName), Results: store.NewResults(db, cfg.TableName),
		Webhook: &hold.HTTPWebhook{Client: &http.Client{Timeout: ask.WebhookTimeout}, Now: time.Now},
		Events:  bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		Target: func(ctx context.Context, programID string) (hold.Target, error) {
			return hold.ReadTarget(ctx, executors, secrets, cfg.Stage, programID)
		},
		OnTimeout: func(ctx context.Context, programID string) (string, error) {
			return hold.ReadOnTimeout(ctx, store.NewPrograms(db, cfg.TableName), programID)
		},
		Sleep: dataset.SleepContext, Now: time.Now,
	}
}

func buildFixDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) fix.Deps {
	return fix.Deps{
		Actions: store.NewActions(db, cfg.TableName), Attempts: store.NewFixes(db, cfg.TableName),
		Jobs:   glueJobs{client: glue.NewFromConfig(awsCfg)},
		Events: bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName), Owners: store.NewOrgs(db, cfg.TableName), Stage: cfg.Stage, Now: time.Now,
	}
}

func buildRouteDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) route.Deps {
	client := &http.Client{Timeout: ask.WebhookTimeout}
	return route.Deps{
		Actions: store.NewActions(db, cfg.TableName), Days: store.NewRoutes(db, cfg.TableName),
		Senders: route.Senders{
			Webhook: &hold.HTTPWebhook{Client: client, Now: time.Now}, Tools: route.MCPClient{HTTP: client}, Sleep: dataset.SleepContext,
		},
		Events: bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName), Now: time.Now,
	}
}

func buildAppDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, links func(store.Action) (ask.AnswerLinks, error)) appcall.Deps {
	return appcall.Deps{
		Links: func(a store.Action) (answerURL, optOutURL string, err error) {
			l, err := links(a)
			return l.AnswerURL, l.OptOutURL, err
		},
		Actions: store.NewActions(db, cfg.TableName), Installs: store.NewApps(db, cfg.TableName, cfg.Stage),
		Secrets: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)},
		Invoker: app.Caller{Lambda: awslambda.NewFromConfig(awsCfg), HTTP: &http.Client{}},
		Events:  bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName), Stage: cfg.Stage,
		Buckets: store.NewRateBuckets(db, cfg.TableName, cfg.Stage),
		Sleep:   dataset.SleepContext, Now: time.Now,
	}
}

func buildHandOffDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, key []byte, writer *autofill.Writer) handoff.Deps {
	return handoff.Deps{
		Records: writer,
		Actions: store.NewActions(db, cfg.TableName),
		Files:   handoff.S3Files{Client: s3.NewFromConfig(awsCfg), Bucket: cfg.ArtifactsBucket},
		Webhook: &hold.HTTPWebhook{Client: &http.Client{Timeout: ask.WebhookTimeout}, Now: time.Now},
		Events:  bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		Sign: func(runID, actionID string, expires time.Time) string {
			return result.SignToken(key, runID, actionID, expires)
		},
		Sleep: dataset.SleepContext, Now: time.Now,
	}
}

func loadCatalog() app.Catalog {
	c, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		log.Fatalf("start executor: %v", err)
	}
	return c
}

func readAnswerKey(ctx context.Context, awsCfg aws.Config, cfg config.Config) []byte {
	key, err := (&ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}).GetSecret(ctx, cfg.AnswerKeySecret)
	if err != nil {
		log.Fatalf("start executor: %v", err)
	}
	return key
}

func addJitter(d time.Duration) time.Duration { return rand.N(d/4 + 1) }

func main() {
	obs.Install(os.Stdout)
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
	holdDeps, askDeps := buildHoldDeps(awsCfg, cfg, db), buildAskDeps(ctx, awsCfg, cfg, db, writer)
	deps := executeDeps{
		runs:     store.NewRuns(db, cfg.TableName),
		programs: store.NewPrograms(db, cfg.TableName),
		files:    chooser.NewProposalFiles(s3.NewFromConfig(awsCfg), cfg.ArtifactsBucket),
		writer:   writer, executors: store.NewExecutors(db, cfg.TableName),
		ask: askDeps, hold: holdDeps,
		fix:     buildFixDeps(awsCfg, cfg, db),
		route:   buildRouteDeps(awsCfg, cfg, db),
		handoff: buildHandOffDeps(awsCfg, cfg, db, readAnswerKey(ctx, awsCfg, cfg), writer),
		apps:    buildAppDeps(awsCfg, cfg, db, askDeps.Links),
		catalog: loadCatalog(),
		secrets: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)},
		results: result.Deps{
			Actions: store.NewActions(db, cfg.TableName), Results: store.NewResults(db, cfg.TableName), Holds: holdDeps,
			Rows:   chooser.NewProposalWriter(fh, cfg.ResultsStream, dataset.SleepContext),
			Events: bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName), Now: time.Now,
		},
		now: time.Now,
	}
	deps.jobs = result.JobDeps{Deps: deps.results, Jobs: deps.fix.Jobs.(glueJobs), Attempts: store.NewFixes(db, cfg.TableName),
		Slots: runningSlots{budgets: arbiter.NewDynamoBudgets(db, cfg.TableName)}}
	lambda.Start(newHandler(deps))
}
