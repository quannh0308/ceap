package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/understand/check"
	"github.com/quannh0308/ceap/services/internal/understand/cube"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type glueStarter interface {
	StartJobRun(ctx context.Context, in *glue.StartJobRunInput, opts ...func(*glue.Options)) (*glue.StartJobRunOutput, error)
}

type executionStarter interface {
	StartExecution(ctx context.Context, in *sfn.StartExecutionInput, opts ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error)
}

// glueChecks hands the checks to the checks workflow, which sizes, gates and waits for Glue; with no workflow it starts
// the jobs at their default size.
type glueChecks struct {
	client  glueStarter
	jobs    []string
	owners  org.OwnerReader
	queue   executionStarter
	machine string
}

func (g glueChecks) StartChecks(ctx context.Context, datasetID string, version int) error {
	if g.queue != nil {
		return g.queueChecks(ctx, datasetID, version)
	}
	unit, err := org.UnitOf(ctx, g.owners, "dataset", datasetID)
	if err != nil {
		return err
	}
	for _, job := range g.jobs {
		_, err := g.client.StartJobRun(ctx, &glue.StartJobRunInput{
			JobName:   aws.String(job),
			Arguments: map[string]string{"--dataset_id": datasetID, "--dataset_version": strconv.Itoa(version), "--unit": unit},
		})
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
	name := fmt.Sprintf("%s-%d-%d", datasetID, version, time.Now().Unix())
	_, err = g.queue.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(g.machine), Name: aws.String(name[:min(80, len(name))]), Input: aws.String(string(body))})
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

// StartCube starts the cube job on its plan, sized like the ingest workflow sizes it.
func (g glueJobs) StartCube(ctx context.Context, job string, plan cube.Plan, workers, minutes int) error {
	body, err := json.Marshal(plan)
	if err != nil {
		return fmt.Errorf("encode the cube plan of %s: %w", plan.Dataset, err)
	}
	unit, err := org.UnitOf(ctx, g.owners, "dataset", plan.Dataset)
	if err != nil {
		return err
	}
	in := &glue.StartJobRunInput{JobName: aws.String(job), Arguments: map[string]string{"--plan": string(body), "--unit": unit},
		WorkerType: gluetypes.WorkerTypeG1x, NumberOfWorkers: aws.Int32(int32(workers)), Timeout: aws.Int32(int32(minutes)),
		ExecutionClass: gluetypes.ExecutionClassFlex}
	if _, err := g.client.StartJobRun(ctx, in); err != nil {
		return fmt.Errorf("start %s on %s: %w", job, plan.Dataset, err)
	}
	return nil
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

func buildHomeDeps(client glueStarter, queue executionStarter, cfg config.Config, blobs home.BlobStore, owners org.OwnerReader) api.HomeDeps {
	deps := api.HomeDeps{Blobs: blobs, RollupJob: cfg.RollupJob, StatusJob: cfg.StatusJob, BrainJob: cfg.BrainJob}
	if cfg.BrainLearn != "" {
		deps.Learn = learnMachines{queue: queue, learn: cfg.BrainLearn, score: cfg.OutcomeScore, slot: cfg.SlotRun}
	}
	if cfg.RollupJob != "" || cfg.StatusJob != "" {
		deps.Jobs = glueJobs{client: client, owners: owners}
	}
	if cfg.BrainJob != "" {
		deps.Brain = glueJobs{client: client, owners: owners}
	}
	if cfg.CubeJob != "" {
		deps.Cubes, deps.CubeJob = glueJobs{client: client, owners: owners}, cfg.CubeJob
		_ = json.Unmarshal([]byte(cfg.CubeSizing), &deps.CubeSizing)
	}
	return deps
}

// learnMachines start the gated brainlearn and outcomescore workflows with the run's sized steps.
type learnMachines struct {
	queue              executionStarter
	learn, score, slot string
}

func (m learnMachines) StartLearn(ctx context.Context, run brain.LearnRun) error {
	return m.start(ctx, m.learn, run)
}

func (m learnMachines) StartScore(ctx context.Context, run brain.LearnRun) error {
	return m.start(ctx, m.score, run)
}

// StartSlot starts the slot workflow; a stage with no slot machine refuses before any spend.
func (m learnMachines) StartSlot(ctx context.Context, run brain.LearnRun) error {
	if m.slot == "" {
		return &brain.SlotRefusedError{Reason: "this stage has no slot workflow"}
	}
	return m.start(ctx, m.slot, run)
}

func (m learnMachines) start(ctx context.Context, machine string, run brain.LearnRun) error {
	body, err := json.Marshal(run)
	if err != nil {
		return fmt.Errorf("encode the learn run of %s: %w", run.Dataset, err)
	}
	if _, err := m.queue.StartExecution(ctx, &sfn.StartExecutionInput{StateMachineArn: aws.String(machine), Input: aws.String(string(body))}); err != nil {
		return fmt.Errorf("start %s on %s: %w", machine, run.Dataset, err)
	}
	return nil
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
