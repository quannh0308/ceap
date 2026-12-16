package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/scheduler/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

const maxScheduleName = 64

type ScheduleAPI interface {
	CreateSchedule(ctx context.Context, in *scheduler.CreateScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.CreateScheduleOutput, error)
	UpdateSchedule(ctx context.Context, in *scheduler.UpdateScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.UpdateScheduleOutput, error)
	DeleteSchedule(ctx context.Context, in *scheduler.DeleteScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.DeleteScheduleOutput, error)
}

type Scheduler struct {
	API       ScheduleAPI
	TargetARN string
	RoleARN   string
	Now       func() time.Time
}

var rateUnits = map[string]time.Duration{
	"minute": time.Minute, "minutes": time.Minute, "hour": time.Hour, "hours": time.Hour,
	"day": 24 * time.Hour, "days": 24 * time.Hour,
}

func (s Scheduler) firstRun(expr string) *time.Time {
	fields := strings.Fields(strings.TrimSuffix(strings.TrimPrefix(expr, "rate("), ")"))
	if !strings.HasPrefix(expr, "rate(") || len(fields) != 2 {
		return nil
	}
	n, err := strconv.Atoi(fields[0])
	unit, ok := rateUnits[fields[1]]
	if err != nil || !ok || n < 1 {
		return nil
	}
	now := time.Now
	if s.Now != nil {
		now = s.Now
	}
	return aws.Time(now().Add(time.Duration(n) * unit))
}

func ConnectorScheduleName(stage, appID, datasetID string) string {
	return StackName(stage, appID) + "-" + datasetID
}

func (s Scheduler) PutConnectorSchedule(ctx context.Context, link *ConnectorLink) error {
	input, err := json.Marshal(WorkItem{Kind: WorkConnectorRun, AppID: link.AppID, DatasetID: link.DatasetID})
	if err != nil {
		return fmt.Errorf("encode schedule %s: %w", link.ScheduleName, err)
	}
	target := &types.Target{
		Arn: aws.String(s.TargetARN), RoleArn: aws.String(s.RoleARN), Input: aws.String(string(input)),
		RetryPolicy: &types.RetryPolicy{MaximumRetryAttempts: aws.Int32(0)},
	}
	window := &types.FlexibleTimeWindow{Mode: types.FlexibleTimeWindowModeOff}
	start := s.firstRun(link.Schedule)
	_, err = s.API.CreateSchedule(ctx, &scheduler.CreateScheduleInput{
		Name: aws.String(link.ScheduleName), ScheduleExpression: aws.String(link.Schedule), FlexibleTimeWindow: window, Target: target, StartDate: start,
	})
	var exists *types.ConflictException
	if errors.As(err, &exists) {
		_, err = s.API.UpdateSchedule(ctx, &scheduler.UpdateScheduleInput{
			Name: aws.String(link.ScheduleName), ScheduleExpression: aws.String(link.Schedule), FlexibleTimeWindow: window, Target: target, StartDate: start,
		})
	}
	if err != nil {
		return fmt.Errorf("put schedule %s: %w", link.ScheduleName, err)
	}
	return nil
}

func (s Scheduler) DeleteConnectorSchedule(ctx context.Context, name string) error {
	_, err := s.API.DeleteSchedule(ctx, &scheduler.DeleteScheduleInput{Name: aws.String(name)})
	var missing *types.ResourceNotFoundException
	if err != nil && !errors.As(err, &missing) {
		return fmt.Errorf("delete schedule %s: %w", name, err)
	}
	return nil
}

func CheckScheduleName(name string) error {
	if len(name) > maxScheduleName {
		return &dataset.FieldError{Field: "datasetId", Reason: fmt.Sprintf("makes the schedule name %s longer than %d characters", name, maxScheduleName)}
	}
	return nil
}

func CheckConnectorConfig(m *Manifest, config map[string]string) error {
	keys := make([]string, 0, len(config))
	for k := range config {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := checkConfigValue(m, k, config[k]); err != nil {
			return err
		}
	}
	for _, k := range m.Config {
		if _, ok := config[k.Key]; k.Required && !ok {
			return &dataset.FieldError{Field: "config." + k.Key, Reason: "is required"}
		}
	}
	return nil
}

func checkConfigValue(m *Manifest, key, value string) error {
	i := slices.IndexFunc(m.Config, func(k ConfigKey) bool { return k.Key == key })
	field := "config." + key
	switch {
	case i < 0:
		return &dataset.FieldError{Field: field, Reason: "is not a config key of app " + m.App}
	case m.Config[i].Secret:
		return &dataset.FieldError{Field: field, Reason: "is a secret and cannot be set on a connector"}
	}
	if !strings.Contains(value, "://") {
		return nil
	}
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return &dataset.FieldError{Field: field, Reason: "must be an https URL"}
	}
	if !slices.Contains(m.Hosts(), u.Hostname()) {
		return &dataset.FieldError{Field: field, Reason: "host " + u.Hostname() + " is not in the app's network permissions"}
	}
	return nil
}
