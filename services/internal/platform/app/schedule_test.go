package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/scheduler/types"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type fakeSchedules struct {
	created   *scheduler.CreateScheduleInput
	updated   *scheduler.UpdateScheduleInput
	deleted   *scheduler.DeleteScheduleInput
	createErr error
	updateErr error
	deleteErr error
}

func (f *fakeSchedules) CreateSchedule(_ context.Context, in *scheduler.CreateScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.CreateScheduleOutput, error) {
	f.created = in
	return &scheduler.CreateScheduleOutput{}, f.createErr
}

func (f *fakeSchedules) UpdateSchedule(_ context.Context, in *scheduler.UpdateScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.UpdateScheduleOutput, error) {
	f.updated = in
	return &scheduler.UpdateScheduleOutput{}, f.updateErr
}

func (f *fakeSchedules) DeleteSchedule(_ context.Context, in *scheduler.DeleteScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.DeleteScheduleOutput, error) {
	f.deleted = in
	return &scheduler.DeleteScheduleOutput{}, f.deleteErr
}

func scheduledLink() *ConnectorLink {
	link := buildLink()
	link.Schedule, link.ScheduleName = "rate(1 day)", ConnectorScheduleName("dev", link.AppID, link.DatasetID)
	return &link
}

func TestPutConnectorScheduleTargetsTheTrigger(t *testing.T) {
	fake := &fakeSchedules{}
	s := Scheduler{API: fake, TargetARN: "arn:fn:api", RoleARN: "arn:role:scheduler"}
	if err := s.PutConnectorSchedule(context.Background(), scheduledLink()); err != nil {
		t.Fatal(err)
	}
	in := fake.created
	if aws.ToString(in.Name) != "ceap-dev-app-csv-url-connector-online_retail" || aws.ToString(in.ScheduleExpression) != "rate(1 day)" {
		t.Fatalf("schedule %+v", in)
	}
	want := `{"kind":"connector_run","appId":"csv-url-connector","datasetId":"online_retail"}`
	if aws.ToString(in.Target.Input) != want || aws.ToString(in.Target.Arn) != "arn:fn:api" || aws.ToInt32(in.Target.RetryPolicy.MaximumRetryAttempts) != 0 {
		t.Fatalf("target %+v input %s", in.Target, aws.ToString(in.Target.Input))
	}
	if fake.updated != nil {
		t.Fatal("a new schedule must not be updated")
	}
}

func TestPutConnectorScheduleUpdatesAnExistingOne(t *testing.T) {
	fake := &fakeSchedules{createErr: &types.ConflictException{}}
	if err := (Scheduler{API: fake}).PutConnectorSchedule(context.Background(), scheduledLink()); err != nil || fake.updated == nil {
		t.Fatalf("err %v updated %v", err, fake.updated)
	}
	fake.updateErr = errors.New("down")
	if err := (Scheduler{API: fake}).PutConnectorSchedule(context.Background(), scheduledLink()); err == nil {
		t.Fatal("want an error")
	}
}

func TestDeleteConnectorSchedule(t *testing.T) {
	fake := &fakeSchedules{deleteErr: &types.ResourceNotFoundException{}}
	s := Scheduler{API: fake}
	if err := s.DeleteConnectorSchedule(context.Background(), "ceap-dev-app-x-y"); err != nil || aws.ToString(fake.deleted.Name) != "ceap-dev-app-x-y" {
		t.Fatalf("err %v", err)
	}
	fake.deleteErr = errors.New("down")
	if err := s.DeleteConnectorSchedule(context.Background(), "ceap-dev-app-x-y"); err == nil {
		t.Fatal("want an error")
	}
}

func TestPutConnectorScheduleStartsAfterOneInterval(t *testing.T) {
	now := time.Date(2026, 12, 13, 16, 1, 44, 0, time.UTC)
	cases := []struct {
		expr string
		want *time.Time
	}{
		{"rate(1 day)", aws.Time(now.Add(24 * time.Hour))},
		{"rate(2 days)", aws.Time(now.Add(48 * time.Hour))},
		{"rate(6 hours)", aws.Time(now.Add(6 * time.Hour))},
		{"rate(30 minutes)", aws.Time(now.Add(30 * time.Minute))},
		{"cron(0 4 ? * MON *)", nil},
		{"rate(1 week)", nil},
		{"rate(x days)", nil},
	}
	for _, c := range cases {
		fake := &fakeSchedules{createErr: &types.ConflictException{}}
		link := scheduledLink()
		link.Schedule = c.expr
		s := Scheduler{API: fake, Now: func() time.Time { return now }}
		if err := s.PutConnectorSchedule(context.Background(), link); err != nil {
			t.Fatal(err)
		}
		if !equalTime(fake.created.StartDate, c.want) || !equalTime(fake.updated.StartDate, c.want) {
			t.Fatalf("%s: start %v / %v, want %v", c.expr, fake.created.StartDate, fake.updated.StartDate, c.want)
		}
	}
}

func equalTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func TestCheckScheduleName(t *testing.T) {
	if err := CheckScheduleName(ConnectorScheduleName("dev", "csv-url-connector", "online_retail")); err != nil {
		t.Fatal(err)
	}
	if err := CheckScheduleName(ConnectorScheduleName("dev", "csv-url-connector", strings.Repeat("a", 40))); !errors.Is(err, dataset.ErrInvalid) {
		t.Fatalf("err %v", err)
	}
}

func connectorManifest() *Manifest {
	return &Manifest{
		App: "csv-url-connector", Config: []ConfigKey{{Key: "url", Required: true}, {Key: "token", Secret: true}, {Key: "note"}},
		Permissions: []Permission{{Network: []string{"data.example.org"}}},
	}
}

func TestCheckConnectorConfig(t *testing.T) {
	cases := map[string]struct {
		config map[string]string
		field  string
	}{
		"good":          {map[string]string{"url": "https://data.example.org/a.csv", "note": "daily: retail"}, ""},
		"plain value":   {map[string]string{"url": "https://data.example.org/a.csv", "note": "owner/repo"}, ""},
		"missing url":   {map[string]string{"note": "x"}, "config.url"},
		"unknown key":   {map[string]string{"url": "https://data.example.org/a.csv", "other": "x"}, "config.other"},
		"secret key":    {map[string]string{"url": "https://data.example.org/a.csv", "token": "x"}, "config.token"},
		"plain http":    {map[string]string{"url": "http://data.example.org/a.csv"}, "config.url"},
		"other host":    {map[string]string{"url": "https://evil.example.net/a.csv"}, "config.url"},
		"no host given": {map[string]string{"url": "https:///a.csv"}, "config.url"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			err := CheckConnectorConfig(connectorManifest(), tc.config)
			var field *dataset.FieldError
			switch {
			case tc.field == "" && err != nil:
				t.Fatalf("err %v", err)
			case tc.field != "" && (!errors.As(err, &field) || field.Field != tc.field):
				t.Fatalf("want %s, got %v", tc.field, err)
			}
		})
	}
}
