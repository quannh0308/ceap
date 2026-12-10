package main

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
)

type fakeGlueGetter struct {
	asked string
	err   error
}

func (f *fakeGlueGetter) GetJob(_ context.Context, in *glue.GetJobInput, _ ...func(*glue.Options)) (*glue.GetJobOutput, error) {
	f.asked = aws.ToString(in.JobName)
	return &glue.GetJobOutput{}, f.err
}

func TestGlueCheckerAsksForTheJob(t *testing.T) {
	g := &fakeGlueGetter{}
	if err := (glueChecker{client: g}).CheckJob(context.Background(), "ceap-dev-taxi-load"); err != nil || g.asked != "ceap-dev-taxi-load" {
		t.Fatalf("asked %q, err %v", g.asked, err)
	}
	boom := errors.New("boom")
	if err := (glueChecker{client: &fakeGlueGetter{err: boom}}).CheckJob(context.Background(), "j"); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
