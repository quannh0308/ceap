package obs

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch"
	"github.com/aws/aws-sdk-go-v2/service/cloudwatch/types"
)

type fakeAlarms struct {
	pages []*cloudwatch.DescribeAlarmsOutput
	calls []*cloudwatch.DescribeAlarmsInput
	err   error
}

func (f *fakeAlarms) DescribeAlarms(_ context.Context, in *cloudwatch.DescribeAlarmsInput, _ ...func(*cloudwatch.Options)) (*cloudwatch.DescribeAlarmsOutput, error) {
	f.calls = append(f.calls, in)
	if f.err != nil {
		return nil, f.err
	}
	return f.pages[len(f.calls)-1], nil
}

func TestListFiringAlarmsPagesAndSortsNewestFirst(t *testing.T) {
	old, recent := time.Date(2026, 12, 13, 8, 0, 0, 0, time.UTC), time.Date(2026, 12, 13, 9, 0, 0, 0, time.UTC)
	fake := &fakeAlarms{pages: []*cloudwatch.DescribeAlarmsOutput{
		{MetricAlarms: []types.MetricAlarm{{AlarmName: aws.String("ceap-dev-slo-latency"), AlarmDescription: aws.String("slow"), StateUpdatedTimestamp: &old}}, NextToken: aws.String("n")},
		{CompositeAlarms: []types.CompositeAlarm{{AlarmName: aws.String("ceap-dev-slo-any"), AlarmDescription: aws.String("any"), StateUpdatedTimestamp: &recent}}},
	}}
	got, err := Alarms{Client: fake, Prefix: "ceap-dev-"}.ListFiringAlarms(context.Background())
	if err != nil || len(got) != 2 || got[0].Name != "ceap-dev-slo-any" || got[1].Description != "slow" {
		t.Fatalf("alarms %+v, err %v", got, err)
	}
	if aws.ToString(fake.calls[0].AlarmNamePrefix) != "ceap-dev-" || fake.calls[0].StateValue != types.StateValueAlarm || aws.ToString(fake.calls[1].NextToken) != "n" {
		t.Fatalf("calls %+v", fake.calls)
	}
}

func TestListFiringAlarmsWrapsErrors(t *testing.T) {
	boom := errors.New("boom")
	if _, err := (Alarms{Client: &fakeAlarms{err: boom}, Prefix: "p"}).ListFiringAlarms(context.Background()); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
