package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"

	"github.com/quannh0308/ceap/services/internal/platform/gate"
	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	reservationArg = "--reservation"
	unitArg        = "--unit"
	costPKArg      = "--cost_pk"
	costSKArg      = "--cost_sk"
	costStepArg    = "--cost_step"
)

type glueClient interface {
	glueStarter
	GetJob(ctx context.Context, in *glue.GetJobInput, opts ...func(*glue.Options)) (*glue.GetJobOutput, error)
	GetJobRun(ctx context.Context, in *glue.GetJobRunInput, opts ...func(*glue.Options)) (*glue.GetJobRunOutput, error)
}

// stepCosts writes a settled run's actual cost on the item its gate named in the run's arguments.
type stepCosts interface {
	RecordActual(ctx context.Context, pk, sk, step string, a gate.Actual) error
}

// limitedGlue starts a Glue job only when every unit on its path is under its Glue budget, and holds the run's
// largest cost until the run ends.
type limitedGlue struct {
	client glueClient
	limits *org.Limiter
	costs  stepCosts
	now    func() time.Time
}

func newLimitedGlue(client glueClient, limits *org.Limiter, costs stepCosts) *limitedGlue {
	return &limitedGlue{client: client, limits: limits, costs: costs, now: time.Now}
}

// sizeRun fills the run's workers and timeout from the job when the caller left them out, so the reservation and the
// run use the same numbers. It returns the run's largest cost and its timeout.
func (l *limitedGlue) sizeRun(ctx context.Context, in *glue.StartJobRunInput) (*glue.StartJobRunInput, float64, time.Duration, error) {
	next := *in
	if next.Timeout == nil || (next.NumberOfWorkers == nil && next.MaxCapacity == nil) {
		got, err := l.client.GetJob(ctx, &glue.GetJobInput{JobName: in.JobName})
		if err != nil {
			return nil, 0, 0, fmt.Errorf("read job %s: %w", aws.ToString(in.JobName), err)
		}
		fillRun(&next, got.Job)
	}
	timeout := time.Duration(aws.ToInt32(next.Timeout)) * time.Minute
	if next.NumberOfWorkers != nil {
		return &next, org.GlueRunUSD(string(next.WorkerType), int(*next.NumberOfWorkers), timeout), timeout, nil
	}
	return &next, aws.ToFloat64(next.MaxCapacity) * timeout.Hours() * org.USDPerDPUHour, timeout, nil
}

func fillRun(next *glue.StartJobRunInput, job *gluetypes.Job) {
	if next.Timeout == nil {
		next.Timeout = job.Timeout
	}
	if next.NumberOfWorkers != nil || next.MaxCapacity != nil {
		return
	}
	if job.NumberOfWorkers != nil && job.WorkerType != "" {
		next.WorkerType, next.NumberOfWorkers = job.WorkerType, job.NumberOfWorkers
		return
	}
	next.MaxCapacity = job.MaxCapacity
}

func (l *limitedGlue) StartJobRun(ctx context.Context, in *glue.StartJobRunInput, opts ...func(*glue.Options)) (*glue.StartJobRunOutput, error) {
	job := aws.ToString(in.JobName)
	next, usd, timeout, err := l.sizeRun(ctx, in)
	if err != nil {
		return nil, err
	}
	id, err := l.limits.CheckStart(ctx, in.Arguments[unitArg], org.KindGlue, usd, l.now().Add(timeout))
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", job, err)
	}
	if id != "" {
		next.Arguments = maps.Clone(in.Arguments)
		next.Arguments[reservationArg] = id
	}
	out, err := l.client.StartJobRun(ctx, next, opts...)
	if err != nil {
		return nil, errors.Join(err, l.limits.Release(ctx, id))
	}
	return out, nil
}

// RunArgs reads a finished run's arguments and its error message.
func (l *limitedGlue) RunArgs(ctx context.Context, job, runID string) (args map[string]string, message string, err error) {
	got, err := l.client.GetJobRun(ctx, &glue.GetJobRunInput{JobName: aws.String(job), RunId: aws.String(runID)})
	if err != nil {
		return nil, "", fmt.Errorf("read run %s of %s: %w", runID, job, err)
	}
	return got.JobRun.Arguments, aws.ToString(got.JobRun.ErrorMessage), nil
}

// Settle moves a finished run's real cost to spent, DPU seconds times the Glue price, and writes it on the item the
// gate named.
func (l *limitedGlue) Settle(ctx context.Context, job, runID string) error {
	got, err := l.client.GetJobRun(ctx, &glue.GetJobRunInput{JobName: aws.String(job), RunId: aws.String(runID)})
	if err != nil {
		return fmt.Errorf("read run %s of %s: %w", runID, job, err)
	}
	run := got.JobRun
	id := run.Arguments[reservationArg]
	if id == "" {
		return nil
	}
	seconds := aws.ToFloat64(run.DPUSeconds)
	if seconds == 0 {
		seconds = float64(run.ExecutionTime) * aws.ToFloat64(run.MaxCapacity)
	}
	usd := seconds / 3600 * org.DPUHourUSD(string(run.ExecutionClass))
	if err := l.limits.Settle(ctx, id, usd); err != nil {
		return err
	}
	pk, sk, step := run.Arguments[costPKArg], run.Arguments[costSKArg], run.Arguments[costStepArg]
	if l.costs == nil || pk == "" || step == "" {
		return nil
	}
	return l.costs.RecordActual(ctx, pk, sk, step, gate.Actual{USD: usd, DPUSeconds: seconds, StartedAt: aws.ToTime(run.StartedOn),
		EndedAt: aws.ToTime(run.CompletedOn), RunSeconds: int(run.ExecutionTime), Attempt: int(run.Attempt)})
}

// StartScores starts the daily score job once per ranked program, each with the program's unit.
func (l *limitedGlue) StartScores(ctx context.Context, owners org.OwnerReader, job string, programs []json.RawMessage) error {
	var errs []error
	for _, p := range programs {
		var named struct {
			Program string `json:"program"`
		}
		if err := json.Unmarshal(p, &named); err != nil || named.Program == "" {
			errs = append(errs, fmt.Errorf("a ranked program has no name: %s", p))
			continue
		}
		unit, err := org.UnitOf(ctx, owners, "program", named.Program)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		args := map[string]string{"--programs_json": "[" + string(p) + "]", unitArg: unit}
		_, err = l.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: args})
		var limit *org.LimitError
		switch {
		case errors.As(err, &limit):
			slog.WarnContext(ctx, "score stopped by a limit", "program", named.Program, "unit", limit.Unit, "error", err.Error())
		case err != nil:
			errs = append(errs, fmt.Errorf("score %s: %w", named.Program, err))
		}
	}
	return errors.Join(errs...)
}
