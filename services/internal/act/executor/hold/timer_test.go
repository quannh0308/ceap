package hold

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeScheduler struct {
	in  *scheduler.CreateScheduleInput
	err error
}

func (f *fakeScheduler) CreateSchedule(_ context.Context, in *scheduler.CreateScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.CreateScheduleOutput, error) {
	f.in = in
	return &scheduler.CreateScheduleOutput{}, f.err
}

const holdSpec = "program: fraud-check\nactions: [{ kind: hold, max_hold_hours: 24 }]\n"

func TestScheduleTimeoutAtMaxHoldHours(t *testing.T) {
	api := &fakeScheduler{}
	timer := &SchedulerTimer{API: api, Programs: fakePrograms{spec: holdSpec}, Group: "ceap-dev-holds", TargetARN: "arn:fn", RoleARN: "arn:role", Now: func() time.Time { return t0 }}
	if err := timer.ScheduleTimeout(context.Background(), allowedHold("a1")); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(api.in.ScheduleExpression) != "at(2026-12-02T09:00:00)" || aws.ToString(api.in.Name) != "hold-a1" || aws.ToString(api.in.GroupName) != "ceap-dev-holds" {
		t.Fatalf("schedule = %+v", api.in)
	}
	var event timeoutEvent
	if err := json.Unmarshal([]byte(aws.ToString(api.in.Target.Input)), &event); err != nil || event.Event != "timeout" || event.ActionID != "a1" || event.Kind != Kind {
		t.Fatalf("event %+v err %v", event, err)
	}
	api.err = errors.New("boom")
	if err := timer.ScheduleTimeout(context.Background(), allowedHold("a1")); err == nil {
		t.Fatal("want a schedule error")
	}
	timer.Programs = fakePrograms{spec: "program: fraud-check\n"}
	if err := timer.ScheduleTimeout(context.Background(), allowedHold("a1")); err == nil {
		t.Fatal("want a missing hours error")
	}
	timer.Programs = fakePrograms{err: errors.New("boom")}
	if err := timer.ScheduleTimeout(context.Background(), allowedHold("a1")); err == nil {
		t.Fatal("want a read error")
	}
}

type countTimer struct {
	calls int
	err   error
}

func (c *countTimer) ScheduleTimeout(context.Context, store.Action) error {
	c.calls++
	return c.err
}

func TestExecuteHoldStartsTheTimer(t *testing.T) {
	actions := &fakeActions{items: map[string]store.Action{"a1": allowedHold("a1"), "a2": allowedHold("a2")}}
	deps, _ := buildDeps(actions, fakeResults{}, &fakeHook{})
	timer := &countTimer{}
	deps.Timer = timer
	if _, err := ExecuteHold(context.Background(), deps, allowedHold("a1")); err != nil || timer.calls != 1 {
		t.Fatalf("calls %d err %v", timer.calls, err)
	}
	timer.err = errors.New("boom")
	if _, err := ExecuteHold(context.Background(), deps, allowedHold("a2")); err == nil {
		t.Fatal("a failed timer must fail the hold")
	}
}
