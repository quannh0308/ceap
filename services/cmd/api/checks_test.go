package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	gluetypes "github.com/aws/aws-sdk-go-v2/service/glue/types"
	"github.com/aws/aws-sdk-go-v2/service/sfn"

	"github.com/quannh0308/ceap/services/internal/models/brain"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/understand/home"
)

type fakeGlueStarter struct {
	in   *glue.StartJobRunInput
	jobs []string
	err  error
}

func (f *fakeGlueStarter) StartJobRun(_ context.Context, in *glue.StartJobRunInput, _ ...func(*glue.Options)) (*glue.StartJobRunOutput, error) {
	f.in = in
	f.jobs = append(f.jobs, aws.ToString(in.JobName))
	return &glue.StartJobRunOutput{}, f.err
}

func TestGlueChecksStartsTheJobForOneVersion(t *testing.T) {
	fake := &fakeGlueStarter{}
	if err := (glueChecks{client: fake, jobs: []string{"ceap-dev-checks"}, owners: retailOwners()}).StartChecks(context.Background(), "retail", 3); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.in.JobName) != "ceap-dev-checks" || fake.in.Arguments["--dataset_version"] != "3" || fake.in.Arguments["--dataset_id"] != "retail" || fake.in.Arguments["--unit"] != "u_retail" {
		t.Fatalf("in %+v", fake.in)
	}
	fake.err = errors.New("boom")
	if err := (glueChecks{client: fake, jobs: []string{"j"}, owners: retailOwners()}).StartChecks(context.Background(), "retail", 3); err == nil {
		t.Fatal("want error")
	}
}

func TestBuildChecksRunnerNeedsAJob(t *testing.T) {
	if r := buildChecksRunner(&fakeGlueStarter{}, nil, config.Config{}, nil); r != nil {
		t.Fatalf("runner %v", r)
	}
	if r := buildChecksRunner(&fakeGlueStarter{}, nil, config.Config{ChecksJob: "j"}, nil); r == nil {
		t.Fatal("want a runner")
	}
}

func TestGlueChecksStartsTheAnomalyJobToo(t *testing.T) {
	fake := &fakeGlueStarter{}
	r := glueChecks{client: fake, jobs: []string{"ceap-dev-checks", "ceap-dev-anomaly"}, owners: retailOwners()}
	if err := r.StartChecks(context.Background(), "retail", 1); err != nil {
		t.Fatal(err)
	}
	if len(fake.jobs) != 2 || fake.jobs[1] != "ceap-dev-anomaly" {
		t.Fatalf("jobs %v", fake.jobs)
	}
	built, ok := buildChecksRunner(&fakeGlueStarter{}, nil, config.Config{ChecksJob: "c", AnomalyJob: "a"}, nil).(glueChecks)
	if !ok || len(built.jobs) != 2 {
		t.Fatalf("runner %+v", built)
	}
}

func TestGlueJobsPassesThePlan(t *testing.T) {
	fake := &fakeGlueStarter{}
	plan := home.Plan{Dataset: "olist", Table: "rollup_olist_product"}
	if err := (glueJobs{client: fake, owners: retailOwners()}).StartJob(context.Background(), "ceap-dev-rollup", plan); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.in.JobName) != "ceap-dev-rollup" || !strings.Contains(fake.in.Arguments["--plan"], `"table":"rollup_olist_product"`) || fake.in.Arguments["--unit"] != org.RootUnit {
		t.Fatalf("in %+v", fake.in)
	}
	fake.err = errors.New("boom")
	if err := (glueJobs{client: fake, owners: retailOwners()}).StartJob(context.Background(), "j", plan); err == nil {
		t.Fatal("want error")
	}
	if buildHomeDeps(&fakeGlueStarter{}, nil, config.Config{}, nil, nil).Jobs != nil {
		t.Fatal("no job names, no runner")
	}
	if d := buildHomeDeps(&fakeGlueStarter{}, nil, config.Config{RollupJob: "r", StatusJob: "s"}, nil, nil); d.Jobs == nil || d.RollupJob != "r" || d.StatusJob != "s" {
		t.Fatalf("deps %+v", d)
	}
}

func TestGlueJobsStartsTheBrain(t *testing.T) {
	fake := &fakeGlueStarter{}
	plan := brain.Plan{Dataset: "olist", Outcomes: []brain.Outcome{{Name: brain.LowScore}}}
	if err := (glueJobs{client: fake, owners: retailOwners()}).StartBrain(context.Background(), "ceap-dev-brain", plan); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(fake.in.Arguments["--plan"], `"name":"low-score-risk"`) || fake.in.Arguments["--unit"] != org.RootUnit {
		t.Fatalf("in %+v", fake.in)
	}
	fake.err = errors.New("boom")
	if err := (glueJobs{client: fake, owners: retailOwners()}).StartBrain(context.Background(), "j", plan); err == nil {
		t.Fatal("want error")
	}
	if d := buildHomeDeps(&fakeGlueStarter{}, nil, config.Config{BrainJob: "b"}, nil, nil); d.Brain == nil || d.BrainJob != "b" {
		t.Fatalf("deps %+v", d)
	}
}

func retailOwners() *orgtest.Mem {
	m := orgtest.Example()
	m.Owners["dataset|retail"] = org.Owner{Kind: "dataset", ID: "retail", Unit: "u_retail"}
	return m
}

type fakeExecutions struct {
	in  *sfn.StartExecutionInput
	err error
}

func (f *fakeExecutions) StartExecution(_ context.Context, in *sfn.StartExecutionInput, _ ...func(*sfn.Options)) (*sfn.StartExecutionOutput, error) {
	f.in = in
	return &sfn.StartExecutionOutput{}, f.err
}

func TestGlueChecksHandsEveryRunToTheSizedWorkflow(t *testing.T) {
	queue := &fakeExecutions{}
	starter := &fakeGlueStarter{}
	r := glueChecks{client: starter, jobs: []string{"ceap-dev-checks"}, owners: retailOwners(), queue: queue, machine: "arn:checks"}
	if err := r.StartChecks(context.Background(), "tlc_yellow", 2); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(queue.in.StateMachineArn) != "arn:checks" || aws.ToString(queue.in.Input) != `{"id":"tlc_yellow","version":2}` || starter.in != nil {
		t.Fatalf("queued %+v, glue %+v", queue.in, starter.in)
	}
	if !strings.HasPrefix(aws.ToString(queue.in.Name), "tlc_yellow-2-") {
		t.Fatalf("execution name %q does not start with the dataset and version", aws.ToString(queue.in.Name))
	}
	queue.err = errors.New("throttled")
	if err := r.StartChecks(context.Background(), "tlc_yellow", 2); err == nil || !strings.Contains(err.Error(), "queue the checks of tlc_yellow version 2") {
		t.Fatalf("err = %v", err)
	}
}

func TestGlueChecksWithNoWorkflowReturnsTheBusyError(t *testing.T) {
	r := glueChecks{client: &fakeGlueStarter{err: &gluetypes.ConcurrentRunsExceededException{}}, jobs: []string{"j"}, owners: retailOwners()}
	var busy *gluetypes.ConcurrentRunsExceededException
	if err := r.StartChecks(context.Background(), "retail", 1); !errors.As(err, &busy) {
		t.Fatalf("err = %v", err)
	}
	built := buildChecksRunner(&fakeGlueStarter{}, &fakeExecutions{}, config.Config{ChecksJob: "c", ChecksMachine: "arn:m"}, nil).(glueChecks)
	if built.machine != "arn:m" || built.queue == nil {
		t.Fatalf("runner %+v", built)
	}
}
