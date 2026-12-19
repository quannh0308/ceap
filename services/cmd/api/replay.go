package main

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/sns"
	snstypes "github.com/aws/aws-sdk-go-v2/service/sns/types"

	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

type snsPublisher interface {
	Publish(ctx context.Context, in *sns.PublishInput, opts ...func(*sns.Options)) (*sns.PublishOutput, error)
}

// replayJobs starts the forecast job on the data up to an origin day, through the Glue budget check.
type replayJobs struct {
	client glueStarter
	owners org.OwnerReader
	job    string
}

func (r replayJobs) StartReplay(ctx context.Context, dataset string, version int, runID, origin string) error {
	unit, err := org.UnitOf(ctx, r.owners, "dataset", dataset)
	if err != nil {
		return err
	}
	args := map[string]string{"--dataset_id": dataset, "--dataset_version": strconv.Itoa(version), "--run_id": runID, "--origin": origin,
		"--personal_key": "false", unitArg: unit, costStepArg: "find-forecast"}
	if _, err := r.client.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(r.job), Arguments: args}); err != nil {
		return fmt.Errorf("start the replay forecast of %s: %w", dataset, err)
	}
	return nil
}

// testTopic is the stage's test topic for replay plans; only a test queue reads it.
type testTopic struct {
	client snsPublisher
	arn    string
}

func (t testTopic) PublishPlan(ctx context.Context, body string) (string, error) {
	out, err := t.client.Publish(ctx, &sns.PublishInput{TopicArn: aws.String(t.arn), Message: aws.String(body),
		MessageAttributes: map[string]snstypes.MessageAttributeValue{"replay": {DataType: aws.String("String"), StringValue: aws.String("true")}}})
	if err != nil {
		return "", fmt.Errorf("publish the replay plan: %w", err)
	}
	return aws.ToString(out.MessageId), nil
}

func (t testTopic) Name() string { return t.arn[strings.LastIndex(t.arn, ":")+1:] }

func buildPeakReplay(client glueStarter, publisher snsPublisher, cfg config.Config, owners org.OwnerReader) api.PeakReplayDeps {
	if cfg.ForecastJob == "" || cfg.PushTestTopic == "" {
		return api.PeakReplayDeps{}
	}
	return api.PeakReplayDeps{Jobs: replayJobs{client: client, owners: owners, job: cfg.ForecastJob}, Topic: testTopic{client: publisher, arn: cfg.PushTestTopic}}
}
