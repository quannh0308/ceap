package dataset

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/google/go-cmp/cmp"
)

type fakePostPresigner struct {
	in   *s3.PutObjectInput
	opts s3.PresignPostOptions
	err  error
}

func (f *fakePostPresigner) PresignPostObject(_ context.Context, in *s3.PutObjectInput, opts ...func(*s3.PresignPostOptions)) (*s3.PresignedPostRequest, error) {
	f.in = in
	for _, o := range opts {
		o(&f.opts)
	}
	if f.err != nil {
		return nil, f.err
	}
	return &s3.PresignedPostRequest{URL: "https://landing.s3", Values: map[string]string{"policy": "p"}}, nil
}

func TestS3PresignerLimitsSizeKeyAndTime(t *testing.T) {
	fake := &fakePostPresigner{}
	key := "uploads/online_retail/1/online_retail.csv"
	upload, err := NewS3Presigner(fake, "landing").PresignUpload(context.Background(), key, MaxUploadBytes, UploadTTL)
	if err != nil {
		t.Fatal(err)
	}
	if aws.ToString(fake.in.Bucket) != "landing" || aws.ToString(fake.in.Key) != key || fake.opts.Expires != 15*time.Minute {
		t.Fatalf("presign input = %+v %+v", fake.in, fake.opts)
	}
	wantConditions := []any{[]any{"content-length-range", 1, int64(1 << 30)}}
	if diff := cmp.Diff(wantConditions, fake.opts.Conditions); diff != "" {
		t.Fatalf("conditions mismatch (-want +got):\n%s", diff)
	}
	want := Upload{URL: "https://landing.s3", Fields: map[string]string{"policy": "p", "key": key}}
	if diff := cmp.Diff(want, upload); diff != "" {
		t.Fatalf("upload mismatch (-want +got):\n%s", diff)
	}
}

func TestS3PresignerWrapsErrors(t *testing.T) {
	boom := errors.New("boom")
	_, err := NewS3Presigner(&fakePostPresigner{err: boom}, "b").PresignUpload(context.Background(), "k", 1, time.Minute)
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}
