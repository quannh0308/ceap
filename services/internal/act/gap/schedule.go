package gap

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/scheduler/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

type ScheduleAPI interface {
	CreateSchedule(ctx context.Context, in *scheduler.CreateScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.CreateScheduleOutput, error)
	UpdateSchedule(ctx context.Context, in *scheduler.UpdateScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.UpdateScheduleOutput, error)
	DeleteSchedule(ctx context.Context, in *scheduler.DeleteScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.DeleteScheduleOutput, error)
}

// ScheduledRun is the event a program schedule sends to the API function to start one live run.
type ScheduledRun struct {
	ScheduledRun string `json:"scheduledRun"`
}

type ProgramScheduler struct {
	API       ScheduleAPI
	Stage     string
	TargetARN string
	RoleARN   string
}

func ProgramScheduleName(stage, programID string) string {
	return "ceap-" + stage + "-program-" + programID
}

func (s ProgramScheduler) SyncSchedule(ctx context.Context, spec program.Spec) error {
	name := ProgramScheduleName(s.Stage, spec.Program)
	expr, ok := program.ScheduleExpression(spec.Schedule)
	if !program.IsScheduled(spec) || !ok {
		return s.deleteSchedule(ctx, name)
	}
	input, err := json.Marshal(ScheduledRun{ScheduledRun: spec.Program})
	if err != nil {
		return fmt.Errorf("encode schedule %s: %w", name, err)
	}
	target := &types.Target{
		Arn: aws.String(s.TargetARN), RoleArn: aws.String(s.RoleARN), Input: aws.String(string(input)),
		RetryPolicy: &types.RetryPolicy{MaximumRetryAttempts: aws.Int32(0)},
	}
	window := &types.FlexibleTimeWindow{Mode: types.FlexibleTimeWindowModeOff}
	_, err = s.API.CreateSchedule(ctx, &scheduler.CreateScheduleInput{
		Name: aws.String(name), ScheduleExpression: aws.String(expr), ScheduleExpressionTimezone: aws.String("UTC"), FlexibleTimeWindow: window, Target: target,
	})
	var exists *types.ConflictException
	if errors.As(err, &exists) {
		_, err = s.API.UpdateSchedule(ctx, &scheduler.UpdateScheduleInput{
			Name: aws.String(name), ScheduleExpression: aws.String(expr), ScheduleExpressionTimezone: aws.String("UTC"), FlexibleTimeWindow: window, Target: target,
		})
	}
	if err != nil {
		return fmt.Errorf("put schedule %s: %w", name, err)
	}
	return nil
}

func (s ProgramScheduler) deleteSchedule(ctx context.Context, name string) error {
	_, err := s.API.DeleteSchedule(ctx, &scheduler.DeleteScheduleInput{Name: aws.String(name)})
	var missing *types.ResourceNotFoundException
	if err != nil && !errors.As(err, &missing) {
		return fmt.Errorf("delete schedule %s: %w", name, err)
	}
	return nil
}
