package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"sync"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/platform/org"
)

const (
	reservationArg = "--reservation"
	unitArg        = "--unit"
)

type glueClient interface {
	glueStarter
	GetJob(ctx context.Context, in *glue.GetJobInput, opts ...func(*glue.Options)) (*glue.GetJobOutput, error)
	GetJobRun(ctx context.Context, in *glue.GetJobRunInput, opts ...func(*glue.Options)) (*glue.GetJobRunOutput, error)
}

type jobCost struct {
	usd     float64
	timeout time.Duration
}

// limitedGlue starts a Glue job only when every unit on its path is under its Glue budget, and holds the job's
// largest cost until the job ends.
type limitedGlue struct {
	client glueClient
	limits *org.Limiter
	now    func() time.Time

	mu    sync.Mutex
	costs map[string]jobCost
}

func newLimitedGlue(client glueClient, limits *org.Limiter) *limitedGlue {
	return &limitedGlue{client: client, limits: limits, now: time.Now, costs: map[string]jobCost{}}
}

// costOf is the job's DPU count times its timeout in hours times the Glue price.
func (l *limitedGlue) costOf(ctx context.Context, job string) (jobCost, error) {
	l.mu.Lock()
	c, ok := l.costs[job]
	l.mu.Unlock()
	if ok {
		return c, nil
	}
	got, err := l.client.GetJob(ctx, &glue.GetJobInput{JobName: aws.String(job)})
	if err != nil {
		return jobCost{}, fmt.Errorf("read job %s: %w", job, err)
	}
	dpu, minutes := aws.ToFloat64(got.Job.MaxCapacity), float64(aws.ToInt32(got.Job.Timeout))
	c = jobCost{usd: dpu * minutes / 60 * org.USDPerDPUHour, timeout: time.Duration(minutes) * time.Minute}
	l.mu.Lock()
	l.costs[job] = c
	l.mu.Unlock()
	return c, nil
}

func (l *limitedGlue) StartJobRun(ctx context.Context, in *glue.StartJobRunInput, opts ...func(*glue.Options)) (*glue.StartJobRunOutput, error) {
	job := aws.ToString(in.JobName)
	c, err := l.costOf(ctx, job)
	if err != nil {
		return nil, err
	}
	id, err := l.limits.CheckStart(ctx, in.Arguments[unitArg], org.KindGlue, c.usd, l.now().Add(c.timeout))
	if err != nil {
		return nil, fmt.Errorf("start %s: %w", job, err)
	}
	next := *in
	if id != "" {
		next.Arguments = maps.Clone(in.Arguments)
		next.Arguments[reservationArg] = id
	}
	out, err := l.client.StartJobRun(ctx, &next, opts...)
	if err != nil {
		return nil, errors.Join(err, l.limits.Release(ctx, id))
	}
	return out, nil
}

// Settle moves a finished run's real cost to spent: DPU seconds times the Glue price.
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
	return l.limits.Settle(ctx, id, seconds/3600*org.USDPerDPUHour)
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
