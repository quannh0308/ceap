package awsflows

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/eventbridge"
	ebtypes "github.com/aws/aws-sdk-go-v2/service/eventbridge/types"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/scheduler"
	schedtypes "github.com/aws/aws-sdk-go-v2/service/scheduler/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"
	sfntypes "github.com/aws/aws-sdk-go-v2/service/sfn/types"

	"github.com/quannh0308/ceap/services/internal/models/pipeline"
)

var t0 = time.Date(2026, 12, 18, 10, 0, 0, 0, time.UTC)

type fakeSFN struct {
	history  []sfntypes.HistoryEvent
	lastHist *sfn.GetExecutionHistoryInput
	calls    int
}

func (f *fakeSFN) DescribeStateMachine(_ context.Context, in *sfn.DescribeStateMachineInput, _ ...func(*sfn.Options)) (*sfn.DescribeStateMachineOutput, error) {
	f.calls++
	if aws.ToString(in.StateMachineArn) != "arn:aws:states:r:a:stateMachine:ceap-dev-run" {
		return nil, errors.New("wrong arn " + aws.ToString(in.StateMachineArn))
	}
	def := `{"StartAt":"A","States":{"A":{"Type":"Pass","Next":"M"},"M":{"Type":"Map","ItemProcessor":{"States":{"B":{"Type":"Pass"}}}},"P":{"Type":"Parallel","Branches":[{"States":{"C":{}}}]}}}`
	return &sfn.DescribeStateMachineOutput{Definition: aws.String(def)}, nil
}

func (f *fakeSFN) ListExecutions(_ context.Context, _ *sfn.ListExecutionsInput, _ ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error) {
	return &sfn.ListExecutionsOutput{Executions: []sfntypes.ExecutionListItem{
		{Name: aws.String("shop-1"), ExecutionArn: aws.String("arn:1"), Status: sfntypes.ExecutionStatusSucceeded, StartDate: aws.Time(t0), StopDate: aws.Time(t0.Add(time.Minute))},
		{Name: aws.String("shopping-2"), ExecutionArn: aws.String("arn:2"), Status: sfntypes.ExecutionStatusRunning, StartDate: aws.Time(t0)},
	}}, nil
}

func (f *fakeSFN) GetExecutionHistory(_ context.Context, in *sfn.GetExecutionHistoryInput, _ ...func(*sfn.Options)) (*sfn.GetExecutionHistoryOutput, error) {
	f.lastHist = in
	if aws.ToString(in.ExecutionArn) == "arn:gone" {
		return nil, &sfntypes.ExecutionDoesNotExist{}
	}
	return &sfn.GetExecutionHistoryOutput{Events: f.history}, nil
}

func entered(name string, at time.Time) sfntypes.HistoryEvent {
	return sfntypes.HistoryEvent{Timestamp: aws.Time(at), StateEnteredEventDetails: &sfntypes.StateEnteredEventDetails{Name: aws.String(name)}}
}

func exited(name string, at time.Time) sfntypes.HistoryEvent {
	return sfntypes.HistoryEvent{Timestamp: aws.Time(at), StateExitedEventDetails: &sfntypes.StateExitedEventDetails{Name: aws.String(name)}}
}

func newestFirst(events ...sfntypes.HistoryEvent) []sfntypes.HistoryEvent {
	slices.Reverse(events)
	return events
}

func TestTheRunningStateIsTheNewestEnteredStateThatHasNotExited(t *testing.T) {
	s := &fakeSFN{history: newestFirst(entered("ReadRun", t0), exited("ReadRun", t0.Add(2*time.Second)), entered("GapJob", t0.Add(3*time.Second)))}
	f := &FlowReads{SFN: s, StatesPrefix: "arn:aws:states:r:a:"}
	p, err := f.ReadProgress(context.Background(), "ceap-dev-run", "arn:exec")
	if err != nil || p.Running != "GapJob" || p.Failed != "" || p.Seconds["ReadRun"] != 2 {
		t.Fatalf("progress %+v %v", p, err)
	}
	if aws.ToBool(s.lastHist.IncludeExecutionData) || !s.lastHist.ReverseOrder {
		t.Fatalf("history read with execution data: %+v", s.lastHist)
	}
}

func TestAFailedTaskNamesItsStateAndErrorWithoutExecutionData(t *testing.T) {
	s := &fakeSFN{history: newestFirst(
		entered("GapJob", t0),
		sfntypes.HistoryEvent{Timestamp: aws.Time(t0), TaskFailedEventDetails: &sfntypes.TaskFailedEventDetails{Error: aws.String("Glue.ConcurrentRunsExceededException")}},
		entered("RecordFailure", t0.Add(time.Second)), exited("RecordFailure", t0.Add(2*time.Second)), entered("RunFailed", t0.Add(2*time.Second)),
		sfntypes.HistoryEvent{Timestamp: aws.Time(t0), ExecutionFailedEventDetails: &sfntypes.ExecutionFailedEventDetails{Error: aws.String("RunError")}},
	)}
	p, _ := (&FlowReads{SFN: s}).ReadProgress(context.Background(), "", "arn:exec")
	if p.Failed != "GapJob" || p.Error != "Glue.ConcurrentRunsExceededException" || p.Running != "" {
		t.Fatalf("progress %+v", p)
	}
	s.history = newestFirst(entered("A", t0), sfntypes.HistoryEvent{ExecutionTimedOutEventDetails: &sfntypes.ExecutionTimedOutEventDetails{}})
	if p, _ = (&FlowReads{SFN: s}).ReadProgress(context.Background(), "", "arn:other"); p.Error != "States.Timeout" || p.Running != "" {
		t.Fatalf("timeout %+v", p)
	}
	if p, err := (&FlowReads{SFN: s}).ReadProgress(context.Background(), "", "arn:gone"); err != nil || p.Running != "" {
		t.Fatalf("a gone execution %+v %v", p, err)
	}
}

func TestStatesIncludeNestedOnesAndAreCachedFor5Minutes(t *testing.T) {
	s := &fakeSFN{}
	now := t0
	f := &FlowReads{SFN: s, StatesPrefix: "arn:aws:states:r:a:", Now: func() time.Time { return now }}
	states, err := f.ReadStates(context.Background(), "ceap-dev-run")
	slices.Sort(states)
	if err != nil || !slices.Equal(states, []string{"A", "B", "C", "M", "P"}) {
		t.Fatalf("states %v %v", states, err)
	}
	_, _ = f.ReadStates(context.Background(), "ceap-dev-run")
	now = now.Add(statesCacheFor + time.Second)
	_, _ = f.ReadStates(context.Background(), "ceap-dev-run")
	if s.calls != 2 {
		t.Fatalf("describe calls %d", s.calls)
	}
	if _, err := f.ReadStates(context.Background(), "other"); err == nil {
		t.Fatal("a describe error must surface")
	}
}

func TestExecutionsKeepOnlyTheDatasetsNames(t *testing.T) {
	f := &FlowReads{SFN: &fakeSFN{}, StatesPrefix: "arn:aws:states:r:a:"}
	runs, err := f.ListExecutions(context.Background(), "ceap-dev-logrun", "shop")
	if err != nil || len(runs) != 1 || runs[0].ARN != "arn:1" || runs[0].Stop.Sub(runs[0].Start) != time.Minute {
		t.Fatalf("runs %+v %v", runs, err)
	}
	if arn := f.ExecutionARN("ceap-dev-run", "r1"); arn != "arn:aws:states:r:a:execution:ceap-dev-run:r1" {
		t.Fatal(arn)
	}
}

type fakeScheduler struct{}

func (fakeScheduler) GetSchedule(_ context.Context, in *scheduler.GetScheduleInput, _ ...func(*scheduler.Options)) (*scheduler.GetScheduleOutput, error) {
	if aws.ToString(in.Name) == "missing" {
		return nil, &schedtypes.ResourceNotFoundException{}
	}
	if aws.ToString(in.Name) == "denied" {
		return nil, errors.New("denied")
	}
	return &scheduler.GetScheduleOutput{State: schedtypes.ScheduleStateDisabled, ScheduleExpression: aws.String("cron(0 9 ? * MON *)")}, nil
}

type fakeRules struct{ buses []string }

func (f *fakeRules) DescribeRule(_ context.Context, in *eventbridge.DescribeRuleInput, _ ...func(*eventbridge.Options)) (*eventbridge.DescribeRuleOutput, error) {
	f.buses = append(f.buses, aws.ToString(in.EventBusName))
	if aws.ToString(in.EventBusName) != "ceap-dev" {
		return nil, &ebtypes.ResourceNotFoundException{}
	}
	return &eventbridge.DescribeRuleOutput{State: ebtypes.RuleStateEnabled}, nil
}

func TestSchedulesAndRulesReadTheirState(t *testing.T) {
	rules := &fakeRules{}
	f := &FlowReads{Scheduler: fakeScheduler{}, Rules: rules, Bus: "ceap-dev"}
	st, err := f.ReadSchedule(context.Background(), "ceap-dev-program-x")
	if err != nil || !st.Found || st.Enabled || st.Expression != "cron(0 9 ? * MON *)" {
		t.Fatalf("schedule %+v %v", st, err)
	}
	if st, err = f.ReadSchedule(context.Background(), "missing"); err != nil || st.Found {
		t.Fatalf("missing %+v %v", st, err)
	}
	if _, err = f.ReadSchedule(context.Background(), "denied"); err == nil {
		t.Fatal("denied must surface")
	}
	if st, err = f.ReadRule(context.Background(), "ceap-dev-dataset-ready"); err != nil || !st.Enabled || !slices.Equal(rules.buses, []string{"", "ceap-dev"}) {
		t.Fatalf("rule %+v %v %v", st, err, rules.buses)
	}
}

type fakeGlue struct{ pages int }

func (f *fakeGlue) GetJobRuns(_ context.Context, in *glue.GetJobRunsInput, _ ...func(*glue.Options)) (*glue.GetJobRunsOutput, error) {
	f.pages++
	if in.NextToken == nil {
		return &glue.GetJobRunsOutput{NextToken: aws.String("p2"), JobRuns: []gluetypes.JobRun{
			{Id: aws.String("jr_1"), JobRunState: gluetypes.JobRunStateSucceeded, StartedOn: aws.Time(t0), CompletedOn: aws.Time(t0.Add(time.Minute)), DPUSeconds: aws.Float64(120),
				Arguments: map[string]string{"--plan": `{"dataset":"shop","table":"status_shop"}`}},
			{Id: aws.String("jr_2"), Arguments: map[string]string{"--dataset_id": "other"}},
		}}, nil
	}
	return &glue.GetJobRunsOutput{JobRuns: []gluetypes.JobRun{
		{Id: aws.String("jr_3"), Arguments: map[string]string{"--cost_pk": "BRAIN#shop", "--run": "r9", "--mode": "first"}},
		{Id: aws.String("jr_4"), Arguments: map[string]string{"--programs_json": `[{"program":"p","dataset":"shop"}]`}},
	}}, nil
}

type countingSFN struct {
	fakeSFN
	reads int
}

func (c *countingSFN) GetExecutionHistory(ctx context.Context, in *sfn.GetExecutionHistoryInput, o ...func(*sfn.Options)) (*sfn.GetExecutionHistoryOutput, error) {
	c.reads++
	return c.fakeSFN.GetExecutionHistory(ctx, in, o...)
}

func TestAFinishedHistoryIsReadOnceAndARunningOneAgainAfter10Seconds(t *testing.T) {
	now := t0
	done := sfntypes.HistoryEvent{Type: sfntypes.HistoryEventTypeExecutionSucceeded, Timestamp: aws.Time(t0.Add(5 * time.Second))}
	s := &countingSFN{fakeSFN: fakeSFN{history: append([]sfntypes.HistoryEvent{done}, newestFirst(entered("A", t0), exited("A", t0.Add(time.Second)))...)}}
	f := &FlowReads{SFN: s, Now: func() time.Time { return now }}
	for range 3 {
		if _, err := f.ReadProgress(context.Background(), "m", "arn:done"); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Hour)
	}
	if s.reads != 1 {
		t.Fatalf("finished history read %d times", s.reads)
	}
	s.history = newestFirst(entered("A", t0))
	for range 2 {
		_, _ = f.ReadProgress(context.Background(), "m", "arn:running")
		now = now.Add(11 * time.Second)
	}
	if s.reads != 3 {
		t.Fatalf("running history read %d times, want 2 more", s.reads-1)
	}
}

type pagedGlue struct {
	sizes  []int32
	newest []gluetypes.JobRun
	older  []gluetypes.JobRun
}

func (g *pagedGlue) GetJobRuns(_ context.Context, in *glue.GetJobRunsInput, _ ...func(*glue.Options)) (*glue.GetJobRunsOutput, error) {
	g.sizes = append(g.sizes, aws.ToInt32(in.MaxResults))
	if in.NextToken != nil {
		return &glue.GetJobRunsOutput{JobRuns: g.older}, nil
	}
	return &glue.GetJobRunsOutput{JobRuns: g.newest, NextToken: aws.String("p2")}, nil
}

func jobRun(id string) gluetypes.JobRun { return gluetypes.JobRun{Id: aws.String(id)} }

func TestARefreshReadsTheNewest25AndKeepsTheOlderRuns(t *testing.T) {
	now := t0
	g := &pagedGlue{newest: []gluetypes.JobRun{jobRun("b")}, older: []gluetypes.JobRun{jobRun("a")}}
	f := &FlowReads{Glue: g, Now: func() time.Time { return now }}
	_, _ = f.ListJobRuns(context.Background(), "j", pipeline.JobMatch{})
	g.newest = []gluetypes.JobRun{jobRun("c"), jobRun("b")}
	now = now.Add(31 * time.Second)
	runs, err := f.ListJobRuns(context.Background(), "j", pipeline.JobMatch{})
	ids := []string{}
	for _, r := range runs {
		ids = append(ids, r.ID)
	}
	if err != nil || !slices.Equal(ids, []string{"c", "b", "a"}) || !slices.Equal(g.sizes, []int32{200, 200, 25}) {
		t.Fatalf("runs %v sizes %v %v", ids, g.sizes, err)
	}
	g.newest = []gluetypes.JobRun{jobRun("e"), jobRun("d")}
	now = now.Add(31 * time.Second)
	if _, err := f.ListJobRuns(context.Background(), "j", pipeline.JobMatch{}); err != nil || len(g.sizes) != 6 {
		t.Fatalf("a refresh that misses every held run must read all pages again: %v %v", g.sizes, err)
	}
}

func TestJobRunsKeepTheFamilysRunsAcrossPages(t *testing.T) {
	g := &fakeGlue{}
	f := &FlowReads{Glue: g}
	runs, err := f.ListJobRuns(context.Background(), "ceap-dev-status", pipeline.JobMatch{Family: "shop"})
	if err != nil || len(runs) != 3 || runs[0].DPUSeconds != 120 || runs[1].Run != "r9" || runs[1].Mode != "first" || g.pages != 2 {
		t.Fatalf("runs %+v %v pages %d", runs, err, g.pages)
	}
	all, _ := f.ListJobRuns(context.Background(), "ceap-dev-status", pipeline.JobMatch{})
	if len(all) != 4 || g.pages != 2 {
		t.Fatalf("all %d pages %d", len(all), g.pages)
	}
}
