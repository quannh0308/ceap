package main

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"

	"github.com/quannh0308/ceap/services/internal/config"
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
	if err := (glueChecks{client: fake, jobs: []string{"ceap-dev-checks"}}).StartChecks(context.Background(), "retail", 3); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.in.JobName) != "ceap-dev-checks" || fake.in.Arguments["--dataset_version"] != "3" || fake.in.Arguments["--dataset_id"] != "retail" {
		t.Fatalf("in %+v", fake.in)
	}
	fake.err = errors.New("boom")
	if err := (glueChecks{client: fake, jobs: []string{"j"}}).StartChecks(context.Background(), "retail", 3); err == nil {
		t.Fatal("want error")
	}
}

func TestBuildChecksRunnerNeedsAJob(t *testing.T) {
	if r := buildChecksRunner(aws.Config{}, config.Config{}); r != nil {
		t.Fatalf("runner %v", r)
	}
	if r := buildChecksRunner(aws.Config{}, config.Config{ChecksJob: "j"}); r == nil {
		t.Fatal("want a runner")
	}
}

func TestGlueChecksStartsTheAnomalyJobToo(t *testing.T) {
	fake := &fakeGlueStarter{}
	r := glueChecks{client: fake, jobs: []string{"ceap-dev-checks", "ceap-dev-anomaly"}}
	if err := r.StartChecks(context.Background(), "retail", 1); err != nil {
		t.Fatal(err)
	}
	if len(fake.jobs) != 2 || fake.jobs[1] != "ceap-dev-anomaly" {
		t.Fatalf("jobs %v", fake.jobs)
	}
	built, ok := buildChecksRunner(aws.Config{}, config.Config{ChecksJob: "c", AnomalyJob: "a"}).(glueChecks)
	if !ok || len(built.jobs) != 2 {
		t.Fatalf("runner %+v", built)
	}
}
