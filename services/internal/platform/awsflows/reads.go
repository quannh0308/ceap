// Package awsflows reads the AWS resources behind the drawn flows, read-only.
package awsflows

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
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

const (
	flowCacheFor   = 10 * time.Second
	jobsCacheFor   = 30 * time.Second
	ruleCacheFor   = time.Minute
	statesCacheFor = 5 * time.Minute
	jobPages       = 5
	jobRefreshSize = 25
	jobMatchesKept = 20
	executionsKept = 10
	historyPage    = 100
)

type FlowSFN interface {
	DescribeStateMachine(ctx context.Context, in *sfn.DescribeStateMachineInput, opts ...func(*sfn.Options)) (*sfn.DescribeStateMachineOutput, error)
	ListExecutions(ctx context.Context, in *sfn.ListExecutionsInput, opts ...func(*sfn.Options)) (*sfn.ListExecutionsOutput, error)
	GetExecutionHistory(ctx context.Context, in *sfn.GetExecutionHistoryInput, opts ...func(*sfn.Options)) (*sfn.GetExecutionHistoryOutput, error)
}

type FlowScheduler interface {
	GetSchedule(ctx context.Context, in *scheduler.GetScheduleInput, opts ...func(*scheduler.Options)) (*scheduler.GetScheduleOutput, error)
}

type FlowRules interface {
	DescribeRule(ctx context.Context, in *eventbridge.DescribeRuleInput, opts ...func(*eventbridge.Options)) (*eventbridge.DescribeRuleOutput, error)
}

type FlowGlue interface {
	GetJobRuns(ctx context.Context, in *glue.GetJobRunsInput, opts ...func(*glue.Options)) (*glue.GetJobRunsOutput, error)
}

// FlowReads reads the schedules, rules, machines and job runs behind the drawn flows. It only reads: it never starts,
// stops or changes a resource, and it reads execution history without execution data.
type FlowReads struct {
	SFN       FlowSFN
	Scheduler FlowScheduler
	Rules     FlowRules
	Glue      FlowGlue
	// StatesPrefix is "arn:aws:states:<region>:<account>:".
	StatesPrefix string
	Bus          string
	Now          func() time.Time

	mu    sync.Mutex
	cache map[string]cached
	final map[string]pipeline.Progress
	jobs  map[string][]gluetypes.JobRun
}

type cached struct {
	at    time.Time
	value any
}

func remember[T any](f *FlowReads, key string, ttl time.Duration, read func() (T, error)) (T, error) {
	now := time.Now
	if f.Now != nil {
		now = f.Now
	}
	f.mu.Lock()
	if c, ok := f.cache[key]; ok && now().Sub(c.at) < ttl {
		f.mu.Unlock()
		return c.value.(T), nil
	}
	f.mu.Unlock()
	v, err := read()
	if err != nil {
		return v, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.cache == nil {
		f.cache = map[string]cached{}
	}
	f.cache[key] = cached{at: now(), value: v}
	return v, nil
}

func (f *FlowReads) ExecutionARN(machine, name string) string {
	return f.StatesPrefix + "execution:" + machine + ":" + name
}

func (f *FlowReads) ReadSchedule(ctx context.Context, name string) (pipeline.TriggerState, error) {
	return remember(f, "schedule "+name, ruleCacheFor, func() (pipeline.TriggerState, error) {
		out, err := f.Scheduler.GetSchedule(ctx, &scheduler.GetScheduleInput{Name: aws.String(name)})
		var missing *schedtypes.ResourceNotFoundException
		if errors.As(err, &missing) {
			return pipeline.TriggerState{}, nil
		}
		if err != nil {
			return pipeline.TriggerState{}, fmt.Errorf("read schedule %s: %w", name, err)
		}
		return pipeline.TriggerState{Found: true, Enabled: out.State == schedtypes.ScheduleStateEnabled, Expression: aws.ToString(out.ScheduleExpression)}, nil
	})
}

func (f *FlowReads) ReadRule(ctx context.Context, name string) (pipeline.TriggerState, error) {
	return remember(f, "rule "+name, ruleCacheFor, func() (pipeline.TriggerState, error) {
		for _, bus := range []string{"", f.Bus} {
			in := &eventbridge.DescribeRuleInput{Name: aws.String(name)}
			if bus != "" {
				in.EventBusName = aws.String(bus)
			}
			out, err := f.Rules.DescribeRule(ctx, in)
			var missing *ebtypes.ResourceNotFoundException
			if errors.As(err, &missing) {
				continue
			}
			if err != nil {
				return pipeline.TriggerState{}, fmt.Errorf("read rule %s: %w", name, err)
			}
			return pipeline.TriggerState{Found: true, Enabled: out.State == ebtypes.RuleStateEnabled, Expression: aws.ToString(out.ScheduleExpression)}, nil
		}
		return pipeline.TriggerState{}, nil
	})
}

type definition struct {
	States map[string]struct {
		ItemProcessor *definition  `json:"ItemProcessor"`
		Iterator      *definition  `json:"Iterator"`
		Branches      []definition `json:"Branches"`
	} `json:"States"`
}

func (d *definition) names(out []string) []string {
	for name, s := range d.States {
		out = append(out, name)
		for _, sub := range append([]*definition{s.ItemProcessor, s.Iterator}, refs(s.Branches)...) {
			if sub != nil {
				out = sub.names(out)
			}
		}
	}
	return out
}

func refs(ds []definition) []*definition {
	out := make([]*definition, 0, len(ds))
	for i := range ds {
		out = append(out, &ds[i])
	}
	return out
}

func (f *FlowReads) ReadStates(ctx context.Context, machine string) ([]string, error) {
	return remember(f, "states "+machine, statesCacheFor, func() ([]string, error) {
		out, err := f.SFN.DescribeStateMachine(ctx, &sfn.DescribeStateMachineInput{StateMachineArn: aws.String(f.StatesPrefix + "stateMachine:" + machine)})
		if err != nil {
			return nil, fmt.Errorf("describe %s: %w", machine, err)
		}
		var d definition
		if err := json.Unmarshal([]byte(aws.ToString(out.Definition)), &d); err != nil {
			return nil, fmt.Errorf("read the definition of %s: %w", machine, err)
		}
		return d.names(nil), nil
	})
}

func (f *FlowReads) ListExecutions(ctx context.Context, machine, prefix string) ([]pipeline.Execution, error) {
	all, err := remember(f, "executions "+machine, flowCacheFor, func() ([]pipeline.Execution, error) {
		out, err := f.SFN.ListExecutions(ctx, &sfn.ListExecutionsInput{StateMachineArn: aws.String(f.StatesPrefix + "stateMachine:" + machine), MaxResults: 100})
		if err != nil {
			return nil, fmt.Errorf("list executions of %s: %w", machine, err)
		}
		runs := make([]pipeline.Execution, 0, len(out.Executions))
		for i := range out.Executions {
			e := &out.Executions[i]
			runs = append(runs, pipeline.Execution{ARN: aws.ToString(e.ExecutionArn), Name: aws.ToString(e.Name), Status: string(e.Status), Start: aws.ToTime(e.StartDate), Stop: aws.ToTime(e.StopDate)})
		}
		return runs, nil
	})
	var kept []pipeline.Execution
	for _, e := range all {
		if strings.HasPrefix(e.Name, prefix+"-") && len(kept) < executionsKept {
			kept = append(kept, e)
		}
	}
	return kept, err
}

// ReadProgress reads an execution's history. A finished execution's history never changes, so it is kept for the
// life of the reader; a running one is read again after 10 seconds.
func (f *FlowReads) ReadProgress(ctx context.Context, _, execution string) (pipeline.Progress, error) {
	f.mu.Lock()
	p, done := f.final[execution]
	f.mu.Unlock()
	if done {
		return p, nil
	}
	return remember(f, "progress "+execution, flowCacheFor, func() (pipeline.Progress, error) {
		out, err := f.SFN.GetExecutionHistory(ctx, &sfn.GetExecutionHistoryInput{ExecutionArn: aws.String(execution), ReverseOrder: true,
			MaxResults: historyPage, IncludeExecutionData: aws.Bool(false)})
		var missing *sfntypes.ExecutionDoesNotExist
		if errors.As(err, &missing) {
			return pipeline.Progress{}, nil
		}
		if err != nil {
			return pipeline.Progress{}, fmt.Errorf("read history of %s: %w", execution, err)
		}
		p := readProgress(out.Events)
		if len(out.Events) > 0 && finished(&out.Events[0]) {
			f.keepFinal(execution, p)
		}
		return p, nil
	})
}

func (f *FlowReads) keepFinal(execution string, p pipeline.Progress) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.final == nil {
		f.final = map[string]pipeline.Progress{}
	}
	f.final[execution] = p
}

func finished(e *sfntypes.HistoryEvent) bool {
	switch e.Type {
	case sfntypes.HistoryEventTypeExecutionSucceeded, sfntypes.HistoryEventTypeExecutionFailed,
		sfntypes.HistoryEventTypeExecutionAborted, sfntypes.HistoryEventTypeExecutionTimedOut:
		return true
	}
	return false
}

// readProgress walks the history newest first. The newest entered state that has not exited runs. A failed task
// names its error and the state it ran in; a failed execution with no failed task names only the error. Each state
// gets its time from entered to exited.
func readProgress(events []sfntypes.HistoryEvent) pipeline.Progress {
	p := pipeline.Progress{Seconds: map[string]int64{}}
	exited := map[string]time.Time{}
	taskFailed, ended := false, false
	for i := range events {
		e := &events[i]
		if e.StateExitedEventDetails != nil {
			exited[aws.ToString(e.StateExitedEventDetails.Name)] = aws.ToTime(e.Timestamp)
			continue
		}
		if e.StateEnteredEventDetails != nil {
			name := aws.ToString(e.StateEnteredEventDetails.Name)
			if end, ok := exited[name]; ok {
				p.Seconds[name] += int64(end.Sub(aws.ToTime(e.Timestamp)).Seconds())
			}
			p.Running, p.Failed, taskFailed = enteredState(p, name, exited, taskFailed, ended)
			continue
		}
		if code := failureCode(e); code != "" {
			taskFailed = e.ExecutionFailedEventDetails == nil && e.ExecutionTimedOutEventDetails == nil
			ended = true
			if taskFailed || p.Error == "" {
				p.Error = code
			}
		}
	}
	return p
}

// enteredState says what one entered state means: the failed state right after a failed task, else the running one.
func enteredState(p pipeline.Progress, name string, exited map[string]time.Time, taskFailed, ended bool) (running, failed string, stillFailed bool) {
	switch {
	case taskFailed:
		return "", name, false
	case !ended && p.Running == "" && exited[name].IsZero():
		return name, p.Failed, false
	}
	return p.Running, p.Failed, false
}

func failureCode(e *sfntypes.HistoryEvent) string {
	switch {
	case e.TaskFailedEventDetails != nil:
		return aws.ToString(e.TaskFailedEventDetails.Error)
	case e.ExecutionFailedEventDetails != nil:
		return aws.ToString(e.ExecutionFailedEventDetails.Error)
	case e.ExecutionTimedOutEventDetails != nil:
		return "States.Timeout"
	case e.LambdaFunctionFailedEventDetails != nil:
		return aws.ToString(e.LambdaFunctionFailedEventDetails.Error)
	}
	return ""
}

// ListJobRuns reads a job's runs newest first. The first read takes up to 5 pages of 200; a refresh after 30 seconds
// reads only the newest 25 and keeps the older runs it already holds.
func (f *FlowReads) ListJobRuns(ctx context.Context, job string, m pipeline.JobMatch) ([]pipeline.JobRun, error) {
	all, err := remember(f, "jobs "+job, jobsCacheFor, func() ([]gluetypes.JobRun, error) {
		f.mu.Lock()
		held, ok := f.jobs[job]
		f.mu.Unlock()
		if ok {
			return f.refreshJobRuns(ctx, job, held)
		}
		return f.readJobRuns(ctx, job)
	})
	var kept []pipeline.JobRun
	for i := range all {
		if r := &all[i]; len(kept) < jobMatchesKept && (m.Family == "" || familyOf(r.Arguments) == m.Family) {
			kept = append(kept, convertJobRun(r))
		}
	}
	return kept, err
}

func (f *FlowReads) readJobRuns(ctx context.Context, job string) ([]gluetypes.JobRun, error) {
	var runs []gluetypes.JobRun
	in := &glue.GetJobRunsInput{JobName: aws.String(job), MaxResults: aws.Int32(200)}
	for range jobPages {
		out, err := f.Glue.GetJobRuns(ctx, in)
		if err != nil {
			return nil, fmt.Errorf("read job runs of %s: %w", job, err)
		}
		runs = append(runs, out.JobRuns...)
		if out.NextToken == nil {
			break
		}
		in.NextToken = out.NextToken
	}
	f.keepJobRuns(job, runs)
	return runs, nil
}

// refreshJobRuns puts the newest page in front of the held runs. When the page does not reach a held run, more runs
// started than one page holds, so it reads all pages again.
func (f *FlowReads) refreshJobRuns(ctx context.Context, job string, held []gluetypes.JobRun) ([]gluetypes.JobRun, error) {
	out, err := f.Glue.GetJobRuns(ctx, &glue.GetJobRunsInput{JobName: aws.String(job), MaxResults: aws.Int32(jobRefreshSize)})
	if err != nil {
		return nil, fmt.Errorf("refresh job runs of %s: %w", job, err)
	}
	fresh := map[string]bool{}
	for i := range out.JobRuns {
		fresh[aws.ToString(out.JobRuns[i].Id)] = true
	}
	overlap := len(held) == 0 || out.NextToken == nil
	runs := slices.Clone(out.JobRuns)
	for i := range held {
		if fresh[aws.ToString(held[i].Id)] {
			overlap = true
			continue
		}
		runs = append(runs, held[i])
	}
	if !overlap {
		return f.readJobRuns(ctx, job)
	}
	f.keepJobRuns(job, runs[:min(len(runs), jobPages*200)])
	return runs, nil
}

func (f *FlowReads) keepJobRuns(job string, runs []gluetypes.JobRun) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.jobs == nil {
		f.jobs = map[string][]gluetypes.JobRun{}
	}
	f.jobs[job] = runs
}

func convertJobRun(r *gluetypes.JobRun) pipeline.JobRun {
	return pipeline.JobRun{ID: aws.ToString(r.Id), Run: r.Arguments["--run"], Mode: r.Arguments["--mode"], State: string(r.JobRunState),
		Error: aws.ToString(r.ErrorMessage), Start: aws.ToTime(r.StartedOn), Stop: aws.ToTime(r.CompletedOn), DPUSeconds: aws.ToFloat64(r.DPUSeconds)}
}

// familyOf names the family a Glue run works for, from its arguments: the dataset id, the cost record or the plan.
func familyOf(args map[string]string) string {
	if id := args["--dataset_id"]; id != "" {
		return id
	}
	if pk, ok := strings.CutPrefix(args["--cost_pk"], "BRAIN#"); ok {
		return pk
	}
	for _, key := range []string{"--plan", "--spec"} {
		var plan struct {
			Dataset string `json:"dataset"`
		}
		if json.Unmarshal([]byte(args[key]), &plan) == nil && plan.Dataset != "" {
			return plan.Dataset
		}
	}
	var programs []struct {
		Dataset string `json:"dataset"`
	}
	if json.Unmarshal([]byte(args["--programs_json"]), &programs) == nil && len(programs) > 0 {
		return programs[0].Dataset
	}
	return ""
}
