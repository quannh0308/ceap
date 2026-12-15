package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/api"
	"github.com/quannh0308/ceap/services/internal/brain"
	"github.com/quannh0308/ceap/services/internal/check"
	"github.com/quannh0308/ceap/services/internal/config"
	"github.com/quannh0308/ceap/services/internal/home"
)

type glueStarter interface {
	StartJobRun(ctx context.Context, in *glue.StartJobRunInput, opts ...func(*glue.Options)) (*glue.StartJobRunOutput, error)
}

type glueChecks struct {
	client glueStarter
	jobs   []string
}

func (g glueChecks) StartChecks(ctx context.Context, datasetID string, version int) error {
	for _, job := range g.jobs {
		_, err := g.client.StartJobRun(ctx, &glue.StartJobRunInput{
			JobName:   aws.String(job),
			Arguments: map[string]string{"--dataset_id": datasetID, "--dataset_version": strconv.Itoa(version)},
		})
		if err != nil {
			return fmt.Errorf("start %s on %s version %d: %w", job, datasetID, version, err)
		}
	}
	return nil
}

type glueJobs struct{ client glueStarter }

func (g glueJobs) StartJob(ctx context.Context, job string, plan home.Plan) error {
	body, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("encode the %s plan of %s: %w", job, plan.Dataset, err)
	}
	if _, err := g.client.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: map[string]string{"--plan": string(body)}}); err != nil {
		return fmt.Errorf("start %s on %s: %w", job, plan.Dataset, err)
	}
	return nil
}

func (g glueJobs) StartBrain(ctx context.Context, job string, plan brain.Plan) error {
	body, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("encode the brain plan of %s: %w", plan.Dataset, err)
	}
	if _, err := g.client.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: map[string]string{"--plan": string(body)}}); err != nil {
		return fmt.Errorf("start %s on %s: %w", job, plan.Dataset, err)
	}
	return nil
}

func buildHomeDeps(awsCfg aws.Config, cfg config.Config, blobs home.BlobStore) api.HomeDeps {
	deps := api.HomeDeps{Blobs: blobs, RollupJob: cfg.RollupJob, StatusJob: cfg.StatusJob, BrainJob: cfg.BrainJob}
	if cfg.RollupJob != "" || cfg.StatusJob != "" {
		deps.Jobs = glueJobs{client: glue.NewFromConfig(awsCfg)}
	}
	if cfg.BrainJob != "" {
		deps.Brain = glueJobs{client: glue.NewFromConfig(awsCfg)}
	}
	return deps
}

func buildChecksRunner(awsCfg aws.Config, cfg config.Config) check.Runner {
	if cfg.ChecksJob == "" {
		return nil
	}
	jobs := []string{cfg.ChecksJob}
	if cfg.AnomalyJob != "" {
		jobs = append(jobs, cfg.AnomalyJob)
	}
	return glueChecks{client: glue.NewFromConfig(awsCfg), jobs: jobs}
}
