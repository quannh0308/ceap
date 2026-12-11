package main

import (
	"context"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/check"
	"github.com/quannh0308/ceap/services/internal/config"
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
