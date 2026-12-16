package main

import (
	"context"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/act/arbiter"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
)

type glueAPI interface {
	StartJobRun(ctx context.Context, in *glue.StartJobRunInput, opts ...func(*glue.Options)) (*glue.StartJobRunOutput, error)
	GetJobRun(ctx context.Context, in *glue.GetJobRunInput, opts ...func(*glue.Options)) (*glue.GetJobRunOutput, error)
	GetJobRuns(ctx context.Context, in *glue.GetJobRunsInput, opts ...func(*glue.Options)) (*glue.GetJobRunsOutput, error)
}

type glueJobs struct {
	client glueAPI
}

func (g glueJobs) StartJobRun(ctx context.Context, job string, args map[string]string) (string, error) {
	out, err := g.client.StartJobRun(ctx, &glue.StartJobRunInput{JobName: aws.String(job), Arguments: args})
	if err != nil {
		return "", fmt.Errorf("start glue job %s: %w", job, err)
	}
	return aws.ToString(out.JobRunId), nil
}

func (g glueJobs) FindRunByAction(ctx context.Context, job, actionID string) (runID string, found bool, err error) {
	pages := glue.NewGetJobRunsPaginator(g.client, &glue.GetJobRunsInput{JobName: aws.String(job)})
	for pages.HasMorePages() {
		page, err := pages.NextPage(ctx)
		if err != nil {
			return "", false, fmt.Errorf("list runs of glue job %s: %w", job, err)
		}
		for i := range page.JobRuns {
			if page.JobRuns[i].Arguments[fix.ActionIDArg] == actionID {
				return aws.ToString(page.JobRuns[i].Id), true, nil
			}
		}
	}
	return "", false, nil
}

func (g glueJobs) ReadRunArguments(ctx context.Context, job, jobRunID string) (map[string]string, error) {
	out, err := g.client.GetJobRun(ctx, &glue.GetJobRunInput{JobName: aws.String(job), RunId: aws.String(jobRunID)})
	if err != nil {
		return nil, fmt.Errorf("read glue run %s: %w", jobRunID, err)
	}
	return out.JobRun.Arguments, nil
}

type runningSlots struct {
	budgets *arbiter.DynamoBudgets
}

func (r runningSlots) ReleaseRunningSlot(ctx context.Context, day string) error {
	return r.budgets.Release(ctx, day, []arbiter.BudgetKey{arbiter.RunningRerunKey()})
}
