package main

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
	"github.com/quannh0308/ceap/services/internal/understand/brain"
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
	if r := buildChecksRunner(&fakeGlueStarter{}, config.Config{}, nil); r != nil {
		t.Fatalf("runner %v", r)
	}
	if r := buildChecksRunner(&fakeGlueStarter{}, config.Config{ChecksJob: "j"}, nil); r == nil {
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
	built, ok := buildChecksRunner(&fakeGlueStarter{}, config.Config{ChecksJob: "c", AnomalyJob: "a"}, nil).(glueChecks)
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
	if buildHomeDeps(&fakeGlueStarter{}, config.Config{}, nil, nil).Jobs != nil {
		t.Fatal("no job names, no runner")
	}
	if d := buildHomeDeps(&fakeGlueStarter{}, config.Config{RollupJob: "r", StatusJob: "s"}, nil, nil); d.Jobs == nil || d.RollupJob != "r" || d.StatusJob != "s" {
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
	if d := buildHomeDeps(&fakeGlueStarter{}, config.Config{BrainJob: "b"}, nil, nil); d.Brain == nil || d.BrainJob != "b" {
		t.Fatalf("deps %+v", d)
	}
}

func retailOwners() *orgtest.Mem {
	m := orgtest.Example()
	m.Owners["dataset|retail"] = org.Owner{Kind: "dataset", ID: "retail", Unit: "u_retail"}
	return m
}
