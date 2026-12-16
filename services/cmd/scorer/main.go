package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net/http"
	"os"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	awslambda "github.com/aws/aws-sdk-go-v2/service/lambda"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/models/registry"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/bus"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type ObjectReader interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
}

type S3Artifacts struct {
	Client ObjectReader
	Bucket string
}

func (a *S3Artifacts) OpenArtifact(ctx context.Context, key string) (io.ReadCloser, error) {
	out, err := a.Client.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(a.Bucket), Key: aws.String(key)})
	if err != nil {
		return nil, fmt.Errorf("get s3://%s/%s: %w", a.Bucket, key, err)
	}
	return out.Body, nil
}

type LogMetrics struct{}

func (LogMetrics) CountLoadFailure(ctx context.Context, name string) {
	slog.ErrorContext(ctx, "ScorerLoadFailed", "model", name, "metric", "ScorerLoadFailed")
}

func buildOnline(db *dynamodb.Client, cfg config.Config, checker *Checker) *OnlineScorer {
	return &OnlineScorer{
		Programs: checker.Programs, Registry: registry.NewRegistry(db, cfg.TableName), Champions: checker.Champions,
		Store: store.NewOnline(db, cfg.TableName), Now: time.Now,
	}
}

func buildChecker(awsCfg aws.Config, cfg config.Config) *Checker {
	db := dynamodb.NewFromConfig(awsCfg)
	executors := store.NewExecutors(db, cfg.TableName)
	secrets := &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)}
	actions, programs := store.NewActions(db, cfg.TableName), store.NewPrograms(db, cfg.TableName)
	return &Checker{
		Programs: programs, Approvals: store.NewRuns(db, cfg.TableName),
		Champions: &ChampionCache{
			Registry: registry.NewRegistry(db, cfg.TableName), Loader: &S3Artifacts{Client: s3.NewFromConfig(awsCfg), Bucket: cfg.ArtifactsBucket},
			Metrics: LogMetrics{}, Now: time.Now,
		},
		Budgets: arbiter.NewDynamoBudgets(db, cfg.TableName), Actions: actions,
		Holds: hold.Deps{
			Actions: actions, Results: store.NewResults(db, cfg.TableName),
			Webhook: &hold.HTTPWebhook{Client: &http.Client{Timeout: ask.WebhookTimeout}, Now: time.Now},
			Events:  bus.NewPublisher(eventbridge.NewFromConfig(awsCfg), cfg.BusName),
			Target: func(ctx context.Context, programID string) (hold.Target, error) {
				return hold.ReadTarget(ctx, executors, secrets, cfg.Stage, programID)
			},
			Timer: &hold.SchedulerTimer{
				API: scheduler.NewFromConfig(awsCfg), Programs: programs, Group: cfg.HoldGroup,
				TargetARN: cfg.ExecutorARN, RoleARN: cfg.SchedulerRole, Now: time.Now,
			},
			Sleep: dataset.SleepContext, Now: time.Now,
		},
		Asks:  &ExecutorAsks{Client: awslambda.NewFromConfig(awsCfg), ExecutorARN: cfg.ExecutorARN},
		NewID: gap.NewRunID, Now: time.Now,
	}
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	cfg, err := config.LoadScorerConfig(os.Getenv)
	if err != nil {
		log.Fatalf("start scorer: %v", err)
	}
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start scorer: %v", err)
	}
	checker := buildChecker(awsCfg, cfg)
	db := dynamodb.NewFromConfig(awsCfg)
	online := buildOnline(db, cfg, checker)
	deps := api.Deps{Checker: checker, Scorer: online, Org: store.NewOrgManager(db, cfg.TableName, cfg.Stage)}
	handler := api.NewHandler(api.StageGuard(cfg, deps, store.NewOrgs(db, cfg.TableName)))
	lambda.Start(httpadapter.NewV2(handler).ProxyWithContext)
}
