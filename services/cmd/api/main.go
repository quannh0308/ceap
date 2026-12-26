package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/athena"
	"github.com/aws/aws-sdk-go-v2/service/bedrockruntime"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	lambdasvc "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/aws/aws-sdk-go-v2/service/sesv2"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	"github.com/aws/aws-sdk-go-v2/service/sqs"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/handoff"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/logrun"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/app/install"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/athenarun"
	"github.com/quannh0308/ceap/services/internal/platform/awsflows"
	"github.com/quannh0308/ceap/services/internal/platform/bus"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/brief"
	"github.com/quannh0308/ceap/services/internal/understand/built"
	"github.com/quannh0308/ceap/services/internal/understand/business"
)

func buildAskDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) ask.ConnectDeps {
	channels := &ask.Channels{
		SES: sesv2.NewFromConfig(awsCfg), SNS: sns.NewFromConfig(awsCfg),
		HTTP: &http.Client{Timeout: ask.WebhookTimeout}, Now: time.Now,
	}
	return ask.ConnectDeps{
		Configs:   store.NewExecutors(db, cfg.TableName),
		Directory: &ask.UserPool{Client: cognitoidentityprovider.NewFromConfig(awsCfg), PoolID: cfg.UserPoolID},
		Secrets:   &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg), KeyID: cfg.KeyID},
		Checker:   channels,
		Sender:    channels,
	}
}

func buildNeedSender(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) api.NeedSender {
	return api.NeedSender{
		Owners:  store.NewNeeds(db, cfg.TableName),
		Secrets: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg), KeyID: cfg.KeyID},
		Webhook: &ask.Channels{HTTP: &http.Client{Timeout: ask.WebhookTimeout}, Now: time.Now},
		Files:   handoff.S3Files{Client: s3.NewFromConfig(awsCfg), Bucket: cfg.ArtifactsBucket},
	}
}

func buildResultDeps(ctx context.Context, awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) result.Deps {
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	key, err := secrets.GetSecret(ctx, cfg.AnswerKeySecret)
	if err != nil {
		log.Fatalf("start api: %v", err)
	}
	return result.Deps{
		Key: key, Actions: store.NewActions(db, cfg.TableName), Results: store.NewResults(db, cfg.TableName),
		OptOuts: store.NewOptOuts(db, cfg.TableName),
		Rows:    chooser.NewProposalWriter(firehose.NewFromConfig(awsCfg), cfg.ResultsStream, dataset.SleepContext),
		Events:  bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		Holds:   buildHoldDeps(awsCfg, cfg, db, secrets),
	}
}

func buildHoldDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, secrets *ask.SecretStore) hold.Deps {
	executors, specs := store.NewExecutors(db, cfg.TableName), store.NewPrograms(db, cfg.TableName)
	return hold.Deps{
		Actions: store.NewActions(db, cfg.TableName), Results: store.NewResults(db, cfg.TableName),
		Webhook: &hold.HTTPWebhook{Client: &http.Client{Timeout: ask.WebhookTimeout}, Now: time.Now},
		Events:  bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		Target: func(ctx context.Context, programID string) (hold.Target, error) {
			return hold.ReadTarget(ctx, executors, secrets, cfg.Stage, programID)
		},
		OnTimeout: func(ctx context.Context, programID string) (string, error) {
			return hold.ReadOnTimeout(ctx, specs, programID)
		},
		Sleep: dataset.SleepContext, Now: time.Now,
	}
}

func loadCatalog() app.Catalog {
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		log.Fatalf("start api: %v", err)
	}
	return catalog
}

func buildInstaller(awsCfg aws.Config, machine string) api.InstallStarter {
	if machine == "" {
		return nil
	}
	return install.Starter{Client: sfn.NewFromConfig(awsCfg), Machine: machine, Now: time.Now}
}

func buildAppDeployer(awsCfg aws.Config) app.Deployer {
	return app.Deployer{Stacks: cloudformation.NewFromConfig(awsCfg), Secrets: secretsmanager.NewFromConfig(awsCfg)}
}

func buildConnectorDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, datasets *store.Datasets, presigner dataset.Presigner) api.ConnectorDeps {
	connectors := store.NewConnectors(db, cfg.TableName)
	run := app.ConnectorDeps{
		Connectors: connectors, Datasets: datasets, Versions: datasets, Presigner: presigner,
		Invoker: app.Caller{Lambda: lambdasvc.NewFromConfig(awsCfg)}, Keys: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)},
		Stage: cfg.Stage, NewRunID: gap.NewRunID,
	}
	runs := store.NewConnectorRuns(db, cfg.TableName)
	var queue app.WorkQueue
	if cfg.WorkQueueURL != "" {
		queue = app.SQSQueue{API: sqs.NewFromConfig(awsCfg), URL: cfg.WorkQueueURL}
	}
	if cfg.ConnectorTarget == "" || cfg.ConnectorRole == "" {
		return api.ConnectorDeps{Run: run, Runs: runs, Queue: queue}
	}
	schedules := app.Scheduler{API: scheduler.NewFromConfig(awsCfg), TargetARN: cfg.ConnectorTarget, RoleARN: cfg.ConnectorRole}
	return api.ConnectorDeps{Registry: connectors, Schedules: schedules, Run: run, Runs: runs, Queue: queue}
}

func buildUploads(awsCfg aws.Config, cfg config.Config, datasets *store.Datasets) api.UploadDeps {
	client := s3.NewFromConfig(awsCfg)
	parts := dataset.S3Multipart{S3: client, Presign: s3.NewPresignClient(client), Bucket: cfg.LandingBucket}
	return api.UploadDeps{Parts: parts, Versions: datasets, MaxBytes: cfg.UploadMaxBytes}
}

func keptProfiles(athenaClient *athena.Client, db *dynamodb.Client, cfg config.Config) *dataset.AthenaProfileReader {
	profiles := dataset.NewAthenaProfileReader(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext)
	profiles.Keep = store.NewBlobs(db, cfg.TableName)
	return profiles
}

func main() {
	obs.Install(os.Stdout)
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
	datasets, catalog, orgs := store.NewDatasets(db, cfg.TableName), loadCatalog(), store.NewOrgs(db, cfg.TableName)
	presigner := dataset.NewS3Presigner(s3.NewPresignClient(s3.NewFromConfig(awsCfg)), cfg.LandingBucket)
	orgManager, limits, jobs := buildLimits(awsCfg, cfg, db, orgs)
	deps := api.Deps{
		Datasets: datasets, Presigner: presigner, Uploads: buildUploads(awsCfg, cfg, datasets), Connectors: buildConnectorDeps(awsCfg, cfg, db, datasets, presigner),
		Profiles: keptProfiles(athenaClient, db, cfg), Timeline: store.NewTimeline(db, cfg.TableName),
		Sampler:  dataset.NewAthenaRowSampler(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Programs: store.NewPrograms(db, cfg.TableName), Templates: catalog.TemplateFS(), SourceFetch: source.NewSafeClient(net.DefaultResolver, http.DefaultTransport.(*http.Transport).Clone()),
		Apps: catalog, AppRegistry: store.NewApps(db, cfg.TableName, cfg.Stage), NewSigningKey: app.NewSigningKey, AppDeployer: buildAppDeployer(awsCfg), Installer: buildInstaller(awsCfg, cfg.InstallMachine),
		AppEnables: store.NewEnables(db, cfg.TableName), Audit: store.NewAudit(db, cfg.TableName, cfg.Stage),
		Drafter: llm.NewBedrockDrafter(guardBedrock(awsCfg, "drafter"), cfg.BedrockModelID), DatasetVersions: datasets,
		Runs: store.NewRuns(db, cfg.TableName), Catalog: store.NewCatalog(db, cfg.TableName),
		Tokens: &api.DynamoTokens{Client: db, Table: cfg.TableName}, Approvers: api.ExecutorApprovers{Configs: store.NewExecutors(db, cfg.TableName)},
		Starter: unitRuns{Starter: gap.NewStepFunctionsStarter(sfn.NewFromConfig(awsCfg), cfg.RunMachine), owners: orgs},
		Events:  bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
		Ask:     buildAskDeps(awsCfg, cfg, db), Fix: buildFixDeps(awsCfg, cfg, db),
		Route: buildRouteDeps(awsCfg, cfg, db), Hold: buildHoldConnectDeps(awsCfg, cfg, db),
		Results: buildResultDeps(ctx, awsCfg, cfg, db),
		Counts:  store.NewActions(db, cfg.TableName), Candidates: candidate.NewRegistry(db, cfg.TableName),
		ActionDetails: actionDetails{Actions: store.NewActions(db, cfg.TableName), Results: store.NewResults(db, cfg.TableName)},
		Models:        api.ModelDeps{Registry: registry.NewRegistry(db, cfg.TableName), Trainer: unitTrainer{WorkflowStarter: registry.NewStepFunctionsTrainer(sfn.NewFromConfig(awsCfg), cfg.TrainMachine), owners: orgs}},
		Readouts:      buildReadoutDeps(awsCfg, cfg, db, athenaClient), ReceiptFiles: result.S3Files{Client: s3.NewFromConfig(awsCfg), Bucket: cfg.ArtifactsBucket},
		Findings: store.NewFindings(db, cfg.TableName), Checks: buildChecksRunner(jobs, sfn.NewFromConfig(awsCfg), cfg, orgs), Questions: business.JSONStore{Raw: store.NewQuestions(db, cfg.TableName)}, Miner: api.LambdaMiner{Client: lambdasvc.NewFromConfig(awsCfg), Function: cfg.APIFunction}, Briefs: brief.Reader{Converse: guardBedrock(awsCfg, "brief"), Model: brief.Model}, BriefLater: api.LambdaMiner{Client: lambdasvc.NewFromConfig(awsCfg), Function: cfg.APIFunction}, AskLater: api.LambdaMiner{Client: lambdasvc.NewFromConfig(awsCfg), Function: cfg.APIFunction}, ModelsLater: api.LambdaMiner{Client: lambdasvc.NewFromConfig(awsCfg), Function: cfg.APIFunction},
		Worder: buildWorder(awsCfg, cfg), Roles: buildRoleTagger(awsCfg, cfg, store.NewGroups(db, cfg.TableName)), Groups: store.NewGroups(db, cfg.TableName), PackChoices: store.NewPacks(db, cfg.TableName),
		CheckStore: store.NewChecks(db, cfg.TableName), Needs: store.NewNeeds(db, cfg.TableName), Sender: buildNeedSender(awsCfg, cfg, db), Agent: store.NewAgentStore(db, cfg.TableName, cfg.Stage, store.DefaultAgentBudgetUSD),
		Alarms: obs.Alarms{Client: cloudwatch.NewFromConfig(awsCfg), Prefix: "ceap-" + cfg.Stage + "-"}, Shadow: obs.ShadowRefusals{Client: cloudwatch.NewFromConfig(awsCfg), Stage: cfg.Stage}, Schedules: buildProgramSchedules(awsCfg, cfg), Home: buildHomeDeps(jobs, sfn.NewFromConfig(awsCfg), cfg, store.NewBlobs(db, cfg.TableName), orgs),
		Flows: buildFlowReads(awsCfg, cfg), Pins: store.NewPins(db, cfg.TableName), PinObjects: pinObjects{client: s3.NewFromConfig(awsCfg), bucket: cfg.ArtifactsBucket}, Docs: store.NewDocs(db, cfg.TableName), Health: api.HealthDeps{Store: store.NewHealth(db, cfg.TableName), Remedy: store.NewRemedy(db, cfg.TableName), MonitorJob: cfg.MonitorJob},
		Trail: store.NewAudit(db, cfg.TableName, cfg.Stage), MemoWords: guardBedrock(awsCfg, "memo"), QuestionWords: guardBedrock(awsCfg, "questions"), AuditArchive: buildArchive(awsCfg, cfg), Org: orgManager, Limits: limits, Glue: jobs, PeakReplay: buildPeakReplay(jobs, sns.NewFromConfig(awsCfg), cfg, orgs), Imports: buildImportDeps(awsCfg, readImportEnv(os.Getenv), store.NewSources(db, cfg.TableName), datasets, orgs, logrun.Store{Client: db, Table: cfg.TableName}), Names: &ask.UserPool{Client: cognitoidentityprovider.NewFromConfig(awsCfg), PoolID: cfg.UserPoolID}, FreeAsk: api.NewFreeAskDeps(awsCfg, cfg, os.Getenv, modelLedger), Writeup: api.WriteupDeps{Snapshots: buildBuilt(awsCfg, cfg, db, athenaClient, store.NewCatalog(db, cfg.TableName))}, Recipes: buildRecipeDeps(awsCfg, db, cfg.TableName, cfg.ArtifactsBucket, os.Getenv("CEAP_RECIPE_STATE_MACHINES"), os.Getenv("CEAP_RECIPE_EVENTS_FUNCTION"))}
	startLambda(awsCfg, cfg, deps, orgs)
}

// buildFlowReads reads the stage's schedules, rules, machines and job runs for the drawn flows, read-only.
func buildFlowReads(awsCfg aws.Config, cfg config.Config) *awsflows.FlowReads {
	prefix, _, _ := strings.Cut(cfg.RunMachine, "stateMachine:")
	return &awsflows.FlowReads{SFN: sfn.NewFromConfig(awsCfg), Scheduler: scheduler.NewFromConfig(awsCfg), Rules: eventbridge.NewFromConfig(awsCfg),
		Glue: glue.NewFromConfig(awsCfg), StatesPrefix: prefix, Bus: cfg.BusName}
}

func buildLimits(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, orgs *store.Orgs) (*org.Manager, *org.Limiter, *limitedGlue) {
	m := store.NewOrgManager(db, cfg.TableName, cfg.Stage)
	limits := &org.Limiter{Resolver: m.Resolver, Budgets: orgs, Now: time.Now, NewID: gap.NewRunID, StageGlueUSD: org.ReadStageGlueUSD(os.Getenv)}
	jobs := newLimitedGlue(glue.NewFromConfig(awsCfg), limits, store.NewCosts(db, cfg.TableName))
	wireLedger(store.NewCostLedger(db, cfg.TableName), jobs)
	return m, limits, jobs
}

func buildReadoutDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, athenaClient *athena.Client) api.ReadoutDeps {
	return api.ReadoutDeps{
		Queries: readout.NewAthenaRunner(athenaClient, cfg.Workgroup, cfg.TableCatalog, dataset.SleepContext),
		Extras: readout.ExtrasReader{
			Runs: store.NewRuns(db, cfg.TableName), Configs: store.NewExecutors(db, cfg.TableName),
			Objects: s3.NewFromConfig(awsCfg), Bucket: cfg.ArtifactsBucket,
		},
		Stamps: readout.GlueStamper{Client: glue.NewFromConfig(awsCfg), Catalog: cfg.TableCatalog},
	}
}

func buildProgramSchedules(awsCfg aws.Config, cfg config.Config) api.ProgramSchedules {
	if cfg.ProgramRole == "" || cfg.APIFunction == "" {
		return nil
	}
	return gap.ProgramScheduler{API: scheduler.NewFromConfig(awsCfg), Stage: cfg.Stage, TargetARN: cfg.APIFunction, RoleARN: cfg.ProgramRole}
}

func startLambda(awsCfg aws.Config, cfg config.Config, deps api.Deps, orgs api.OrgRecords) {
	if deps.Org != nil {
		deps.Access = access.NewDecider(deps.Org.Resolver, orgs, nil)
	}
	runs, cost := buildWriteup(awsCfg, cfg, &deps)
	proxy := httpadapter.NewV2(api.WithTestWebhook(cfg.Stage, buildTestWebhookDeps(awsCfg, cfg), api.NewHandler(api.StageGuard(cfg, deps, orgs)))).ProxyWithContext
	srv := api.NewServer(cfg, deps)
	runs.Flows, cost.Members = srv.RunsFlows, srv.FamilyMembers
	lambda.Start(api.RouteEvents(proxy, srv))
}

// modelLedger is the cost ledger every Bedrock try of this command adds to; buildLimits sets it before any Bedrock
// client is built.
var modelLedger llm.Recorder

// wireLedger sends this command's Glue runs, Athena queries and Bedrock tries to the cost ledger.
func wireLedger(ledger *store.CostLedger, jobs *limitedGlue) {
	modelLedger = ledger
	athenarun.SetScanRecorder(ledger)
	jobs.ledger = ledger
}

type actionDetails struct {
	*store.Actions
	*store.Results
}

type titanEmbedder struct{ ragenrich.BedrockEmbedder }

func (t titanEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	e, err := t.BedrockEmbedder.Embed(ctx, text)
	return e.Vector, err
}

func buildRoleTagger(awsCfg aws.Config, cfg config.Config, cache business.VectorCache) business.RoleTagger {
	w := buildWorder(awsCfg, cfg)
	return business.RoleTagger{Embed: w.Embed, Converse: w.Converse, Model: w.Model, Cache: cache}
}

func guardBedrock(awsCfg aws.Config, caller string) *llm.GuardedClient {
	return llm.NewGuardedClient(llm.NewMetered(bedrockruntime.NewFromConfig(awsCfg), modelLedger, store.FamilyOf), caller, slog.Default())
}

func buildWorder(awsCfg aws.Config, cfg config.Config) business.Worder {
	client := guardBedrock(awsCfg, "wording")
	return business.Worder{
		Embed:    titanEmbedder{ragenrich.BedrockEmbedder{Client: client, Model: business.EmbeddingModel}},
		Converse: client, Model: cfg.BedrockModelID,
	}
}

type pinObjects struct {
	client *s3.Client
	bucket string
}

func (p pinObjects) PutObject(ctx context.Context, key string, body []byte) error {
	_, err := p.client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(p.bucket), Key: aws.String(key), Body: bytes.NewReader(body), ContentType: aws.String("application/json")})
	if err != nil {
		return fmt.Errorf("put %s: %w", key, err)
	}
	return nil
}

func (p pinObjects) GetObject(ctx context.Context, key string) ([]byte, error) {
	out, err := p.client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(p.bucket), Key: aws.String(key)})
	if err != nil {
		return nil, fmt.Errorf("get %s: %w", key, err)
	}
	defer out.Body.Close()
	return io.ReadAll(out.Body)
}

type archiveObjects struct {
	client *s3.Client
	bucket string
}

func buildArchive(awsCfg aws.Config, cfg config.Config) api.ArchiveObjects {
	if cfg.AuditBucket == "" {
		return nil
	}
	return archiveObjects{client: s3.NewFromConfig(awsCfg), bucket: cfg.AuditBucket}
}

func (a archiveObjects) PutArchive(ctx context.Context, key string, body []byte) error {
	_, err := a.client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(a.bucket), Key: aws.String(key), Body: bytes.NewReader(body),
		ContentType: aws.String("application/json"), ChecksumAlgorithm: s3types.ChecksumAlgorithmSha256})
	if err != nil {
		return fmt.Errorf("put %s: %w", key, err)
	}
	return nil
}

// buildBuilt reads what CEAP built for each family once a day; a stage without its table bucket names writes none.
func buildBuilt(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client, athenaClient *athena.Client, programs built.ProgramLister) *built.Snapshots {
	tables, personal := os.Getenv("CEAP_TABLE_BUCKET_ARN"), os.Getenv("CEAP_PERSONAL_TABLE_BUCKET_ARN")
	if tables == "" || personal == "" {
		return nil
	}
	blobs := store.NewBlobs(db, cfg.TableName)
	return &built.Snapshots{
		Tables:      &built.S3Tables{HTTP: http.DefaultClient, Credentials: awsCfg.Credentials, Region: awsCfg.Region, Now: time.Now},
		TableBucket: tables, PersonalBucket: personal,
		Sizes:         built.AthenaSizes{Runner: athenarun.Runner{Client: athenaClient, Sleep: dataset.SleepContext, Poll: time.Second, Polls: 300}, Workgroup: cfg.Workgroup, Catalog: cfg.TableCatalog},
		Landing:       built.S3Prefixes{Client: s3.NewFromConfig(awsCfg), Bucket: cfg.LandingBucket},
		LandingBucket: cfg.LandingBucket, Blobs: blobs,
		Counters: append(built.StateCounters(db, cfg.TableName), built.KnowledgeCounter{Blobs: blobs}, built.ProgramCounter{Programs: programs}),
		Now:      time.Now,
	}
}
