package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type glueStarter interface {
	StartJobRun(ctx context.Context, in *glue.StartJobRunInput, opts ...func(*glue.Options)) (*glue.StartJobRunOutput, error)
}

type executionStarter interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

// glueChecks starts the checks jobs at once, and hands them to the checks workflow when Glue has no free run.
type glueChecks struct {
	client  glueStarter
	jobs    []string
	owners  org.OwnerReader
	queue   executionStarter
	machine string
}

func (g glueChecks) StartChecks(ctx context.Context, datasetID string, version int) error {
	unit, err := org.UnitOf(ctx, g.owners, "dataset", datasetID)
	if err != nil {
		return err
	}
	for _, job := range g.jobs {
		_, err := g.client.StartJobRun(ctx, &glue.StartJobRunInput{
			JobName:   aws.String(job),
			Arguments: map[string]string{"--dataset_id": datasetID, "--dataset_version": strconv.Itoa(version), "--unit": unit},
		})
		var busy *gluetypes.ConcurrentRunsExceededException
		if errors.As(err, &busy) && g.queue != nil {
			return g.queueChecks(ctx, datasetID, version)
		}
		if err != nil {
			return fmt.Errorf("start %s on %s version %d: %w", job, datasetID, version, err)
		}
	}
	return nil
}

func (g glueChecks) queueChecks(ctx context.Context, datasetID string, version int) error {
	body, err := json.Marshal(map[string]any{"id": datasetID, "version": version})
	if err != nil {
		return fmt.Errorf("encode the checks input of %s: %w", datasetID, err)
	}
	_, err = g.queue.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(g.machine), Input: aws.String(string(body))})
	if err != nil {
		return fmt.Errorf("queue the checks of %s version %d: %w", datasetID, version, err)
	}
	return nil
}

type glueJobs struct {
	client glueStarter
	owners org.OwnerReader
}

func (g glueJobs) StartJob(ctx context.Context, job string, plan home.Plan) error {
	return g.startPlan(ctx, job, plan.Dataset, plan)
}

func (g glueJobs) StartBrain(ctx context.Context, job string, plan brain.Plan) error {
	return g.startPlan(ctx, job, plan.Dataset, plan)
}

func (g glueJobs) startPlan(ctx context.Context, job, datasetID string, plan any) error {
	body, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("encode the %s plan of %s: %w", job, datasetID, err)
	}
	unit, err := org.UnitOf(ctx, g.owners, "dataset", datasetID)
	if err != nil {
		return err
	}
	args := map[string]string{"--plan": string(body), "--unit": unit}
	if _, err := g.client.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: args}); err != nil {
		return fmt.Errorf("start %s on %s: %w", job, datasetID, err)
	}
	return nil
}

func buildHomeDeps(client glueStarter, cfg config.Config, blobs home.BlobStore, owners org.OwnerReader) api.HomeDeps {
	deps := api.HomeDeps{Blobs: blobs, RollupJob: cfg.RollupJob, StatusJob: cfg.StatusJob, BrainJob: cfg.BrainJob}
	if cfg.RollupJob != "" || cfg.StatusJob != "" {
		deps.Jobs = glueJobs{client: client, owners: owners}
	}
	if cfg.BrainJob != "" {
		deps.Brain = glueJobs{client: client, owners: owners}
	}
	return deps
}

func buildChecksRunner(client glueStarter, queue executionStarter, cfg config.Config, owners org.OwnerReader) check.Runner {
	if cfg.ChecksJob == "" {
		return nil
	}
	jobs := []string{cfg.ChecksJob}
	if cfg.AnomalyJob != "" {
		jobs = append(jobs, cfg.AnomalyJob)
	}
	r := glueChecks{client: client, jobs: jobs, owners: owners}
	if cfg.ChecksMachine != "" {
		r.queue, r.machine = queue, cfg.ChecksMachine
	}
	return r
}
