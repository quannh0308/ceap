package main

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/glue"
	"github.com/aws/aws-sdk-go-v2/service/s3"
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

type fakePutter struct {
	key string
	err error
}

func (f *fakePutter) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.key = aws.ToString(in.Key)
	return &s3.PutObjectOutput{}, f.err
}

func TestSmokeObjectsPutsTheBody(t *testing.T) {
	p := &fakePutter{}
	if err := (smokeObjects{client: p, bucket: "b"}).PutSmokeObject(context.Background(), "smoke/webhooks/x.json", []byte("{}")); err != nil || p.key != "smoke/webhooks/x.json" {
		t.Fatalf("key %q, err %v", p.key, err)
	}
	if err := (smokeObjects{client: &fakePutter{err: errors.New("boom")}}).PutSmokeObject(context.Background(), "k", nil); err == nil {
		t.Fatal("want an error")
	}
}
