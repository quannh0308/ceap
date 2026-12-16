package hold

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/scheduler/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const atLayout = "2006-01-02T15:04:05"

type Timer interface {
	ScheduleTimeout(ctx context.Context, a store.Action) error
}

type SchedulerAPI interface {
	CreateSchedule(ctx context.Context, in *scheduler.CreateScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.CreateScheduleOutput, error)
}

type SchedulerTimer struct {
	API       SchedulerAPI
	Programs  ProgramReader
	Group     string
	TargetARN string
	RoleARN   string
	Now       func() time.Time
}

type timeoutEvent struct {
	RunID    string `json:"runId"`
	Kind     string `json:"kind"`
	ActionID string `json:"actionId"`
	Event    string `json:"event"`
}

func (s *SchedulerTimer) ScheduleTimeout(ctx context.Context, a store.Action) error {
	hours, err := s.readHoldHours(ctx, a.ProgramID)
	if err != nil {
		return err
	}
	input, err := json.Marshal(timeoutEvent{RunID: a.RunID, Kind: Kind, ActionID: a.ActionID, Event: ResultTimeout})
	if err != nil {
		return fmt.Errorf("encode timeout of %s: %w", a.ActionID, err)
	}
	at := s.Now().UTC().Add(time.Duration(hours) * time.Hour)
	_, err = s.API.CreateSchedule(ctx, &scheduler.CreateScheduleInput{
		Name: aws.String("hold-" + a.ActionID), GroupName: aws.String(s.Group),
		ScheduleExpression: aws.String("at(" + at.Format(atLayout) + ")"), ScheduleExpressionTimezone: aws.String("UTC"),
		FlexibleTimeWindow:    &types.FlexibleTimeWindow{Mode: types.FlexibleTimeWindowModeOff},
		ActionAfterCompletion: types.ActionAfterCompletionDelete,
		Target:                &types.Target{Arn: aws.String(s.TargetARN), RoleArn: aws.String(s.RoleARN), Input: aws.String(string(input))},
	})
	if err != nil {
		return fmt.Errorf("schedule timeout of %s: %w", a.ActionID, err)
	}
	return nil
}

func (s *SchedulerTimer) readHoldHours(ctx context.Context, programID string) (int, error) {
	v, err := s.Programs.GetLatestProgram(ctx, programID)
	if err != nil {
		return 0, fmt.Errorf("read max_hold_hours of %s: %w", programID, err)
	}
	b, _ := program.ParseBundle([]byte(v.SpecYAML), nil)
	for i := range b.Spec.Actions {
		if h := b.Spec.Actions[i].MaxHoldHours; b.Spec.Actions[i].Kind == Kind && h != nil {
			return *h, nil
		}
	}
	return 0, fmt.Errorf("program %s sets no max_hold_hours: %w", programID, ErrNotHeld)
}
