package gap

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	"github.com/aws/aws-sdk-go-v2/service/scheduler/types"

	"github.com/quannh0308/ceap/services/internal/act/program"
)

type fakeSchedules struct {
	created, updated []*scheduler.CreateScheduleInput
	deleted          []string
	createErr        error
	deleteErr        error
}

func (f *fakeSchedules) CreateSchedule(_ context.Context, in *scheduler.CreateScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.CreateScheduleOutput, error) {
	f.created = append(f.created, in)
	return &scheduler.CreateScheduleOutput{}, f.createErr
}

func (f *fakeSchedules) UpdateSchedule(_ context.Context, in *scheduler.UpdateScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.UpdateScheduleOutput, error) {
	f.updated = append(f.updated, &scheduler.CreateScheduleInput{Name: in.Name, ScheduleExpression: in.ScheduleExpression, Target: in.Target})
	return &scheduler.UpdateScheduleOutput{}, nil
}

func (f *fakeSchedules) DeleteSchedule(_ context.Context, in *scheduler.DeleteScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.DeleteScheduleOutput, error) {
	f.deleted = append(f.deleted, aws.ToString(in.Name))
	return &scheduler.DeleteScheduleOutput{}, f.deleteErr
}

func newScheduler(api ScheduleAPI) ProgramScheduler {
	return ProgramScheduler{API: api, Stage: "dev", TargetARN: "arn:fn:api", RoleARN: "arn:role:runs"}
}

func TestSyncScheduleCreatesOneWeeklyScheduleThatStartsARun(t *testing.T) {
	api := &fakeSchedules{}
	if err := newScheduler(api).SyncSchedule(context.Background(), program.Spec{Program: "win-back", Schedule: "weekly(MON) 06:00"}); err != nil {
		t.Fatal(err)
	}
	in := api.created[0]
	if aws.ToString(in.Name) != "ceap-dev-program-win-back" || aws.ToString(in.ScheduleExpression) != "cron(00 06 ? * MON *)" ||
		aws.ToString(in.ScheduleExpressionTimezone) != "UTC" || aws.ToString(in.Target.Input) != `{"scheduledRun":"win-back"}` {
		t.Fatalf("schedule %+v target %+v", in, in.Target)
	}
}

func TestSyncScheduleUpdatesAnExistingSchedule(t *testing.T) {
	api := &fakeSchedules{createErr: &types.ConflictException{}}
	if err := newScheduler(api).SyncSchedule(context.Background(), program.Spec{Program: "win-back", Schedule: "daily 07:30"}); err != nil {
		t.Fatal(err)
	}
	if len(api.updated) != 1 || aws.ToString(api.updated[0].ScheduleExpression) != "cron(30 07 * * ? *)" {
		t.Fatalf("updated %+v", api.updated)
	}
}

func TestSyncScheduleRemovesTheScheduleOfAManualProgram(t *testing.T) {
	for _, spec := range []program.Spec{{Program: "win-back"}, {Program: "win-back", Schedule: "manual"}} {
		api := &fakeSchedules{deleteErr: &types.ResourceNotFoundException{}}
		if err := newScheduler(api).SyncSchedule(context.Background(), spec); err != nil {
			t.Fatal(err)
		}
		if len(api.created) != 0 || len(api.deleted) != 1 || api.deleted[0] != "ceap-dev-program-win-back" {
			t.Fatalf("created %d deleted %v", len(api.created), api.deleted)
		}
	}
}

func TestSyncScheduleReportsSchedulerErrors(t *testing.T) {
	boom := errors.New("boom")
	if err := newScheduler(&fakeSchedules{createErr: boom}).SyncSchedule(context.Background(), program.Spec{Program: "p-1", Schedule: "daily 01:00"}); !errors.Is(err, boom) {
		t.Fatalf("create err %v", err)
	}
	if err := newScheduler(&fakeSchedules{deleteErr: boom}).SyncSchedule(context.Background(), program.Spec{Program: "p-1"}); !errors.Is(err, boom) {
		t.Fatalf("delete err %v", err)
	}
}
