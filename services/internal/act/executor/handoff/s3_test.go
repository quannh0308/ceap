package handoff

import (
	"context"
	"errors"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/smithy-go"
)

type fakeS3 struct {
	err error
	in  *s3.PutObjectInput
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	f.in = in
	return &s3.PutObjectOutput{}, f.err
}

func TestS3FilesPutNew(t *testing.T) {
	cases := []struct {
		name    string
		err     error
		created bool
		fails   bool
	}{
		{"new", nil, true, false},
		{"exists", &smithy.GenericAPIError{Code: "PreconditionFailed"}, false, false},
		{"denied", &smithy.GenericAPIError{Code: "AccessDenied"}, false, true},
	}
	for _, c := range cases {
		api := &fakeS3{err: c.err}
		created, err := S3Files{Client: api, Bucket: "b"}.PutNew(context.Background(), "handoff/p/r.jsonl", "application/x-ndjson", []byte("{}"))
		if created != c.created || (err != nil) != c.fails {
			t.Errorf("%s: created %v err %v", c.name, created, err)
		}
		if *api.in.IfNoneMatch != "*" {
			t.Errorf("%s: put must be conditional", c.name)
		}
		if c.fails && !errors.As(err, new(smithy.APIError)) {
			t.Errorf("%s: error must wrap the API error", c.name)
		}
	}
}
