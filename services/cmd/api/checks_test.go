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
	in  *glue.StartJobRunInput
	err error
}

func (f *fakeGlueStarter) StartJobRun(_ context.Context, in *glue.StartJobRunInput, _ ...func(*glue.Options)) (*glue.StartJobRunOutput, error) {
	f.in = in
	return &glue.StartJobRunOutput{}, f.err
}

func TestGlueChecksStartsTheJobForOneVersion(t *testing.T) {
	fake := &fakeGlueStarter{}
	if err := (glueChecks{client: fake, job: "ceap-dev-checks"}).StartChecks(context.Background(), "retail", 3); err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.in.JobName) != "ceap-dev-checks" || fake.in.Arguments["--dataset_version"] != "3" || fake.in.Arguments["--dataset_id"] != "retail" {
		t.Fatalf("in %+v", fake.in)
	}
	fake.err = errors.New("boom")
	if err := (glueChecks{client: fake, job: "j"}).StartChecks(context.Background(), "retail", 3); err == nil {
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
