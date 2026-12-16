package main

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type glueGetter interface {
	GetJob(ctx context.Context, in *glue.GetJobInput, opts ...func(*glue.Options)) (*glue.GetJobOutput, error)
}

type glueChecker struct {
	client glueGetter
}

func (g glueChecker) CheckJob(ctx context.Context, job string) error {
	if _, err := g.client.GetJob(ctx, &glue.GetJobInput{JobName: aws.String(job)}); err != nil {
		return fmt.Errorf("glue job %s: %w", job, err)
	}
	return nil
}

func buildFixDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) fix.ConnectDeps {
	return fix.ConnectDeps{Configs: store.NewExecutors(db, cfg.TableName), Jobs: glueChecker{client: glue.NewFromConfig(awsCfg)}}
}

func buildRouteDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) route.ConnectDeps {
	client := &http.Client{Timeout: ask.WebhookTimeout}
	return route.ConnectDeps{
		Configs: store.NewExecutors(db, cfg.TableName),
		Secrets: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg), KeyID: cfg.KeyID},
		Senders: route.Senders{
			Webhook: &hold.HTTPWebhook{Client: client, Now: time.Now}, Tools: route.MCPClient{HTTP: client},
			Sleep: dataset.SleepContext,
		},
	}
}

func buildHoldConnectDeps(awsCfg aws.Config, cfg config.Config, db *dynamodb.Client) hold.ConnectDeps {
	return hold.ConnectDeps{
		Configs: store.NewExecutors(db, cfg.TableName),
		Secrets: &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg), KeyID: cfg.KeyID},
		Webhook: &hold.HTTPWebhook{Client: &http.Client{Timeout: ask.WebhookTimeout}, Now: time.Now},
	}
}

type s3Putter interface {
	PutObject(ctx context.Context, in *s3.PutObjectInput, opts ...func(*s3.Options)) (*s3.PutObjectOutput, error)
}

type smokeObjects struct {
	client s3Putter
	bucket string
}

func (o smokeObjects) PutSmokeObject(ctx context.Context, key string, body []byte) error {
	_, err := o.client.PutObject(ctx, &s3.PutObjectInput{Bucket: aws.String(o.bucket), Key: aws.String(key), Body: bytes.NewReader(body)})
	if err != nil {
		return fmt.Errorf("put %s: %w", key, err)
	}
	return nil
}

func buildTestWebhookDeps(awsCfg aws.Config, cfg config.Config) api.TestWebhookDeps {
	return api.TestWebhookDeps{
		Secrets:    &ask.SecretStore{Client: secretsmanager.NewFromConfig(awsCfg)},
		Objects:    smokeObjects{client: s3.NewFromConfig(awsCfg), bucket: cfg.ArtifactsBucket},
		NewID:      gap.NewRunID,
		FailStatus: cfg.TestWebhookStatus,
	}
}
