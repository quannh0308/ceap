package result

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
)

type fakeGetter struct{ err error }

func (f fakeGetter) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if f.err != nil {
		return nil, f.err
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(strings.NewReader(*in.Key))}, nil
}

func TestS3FilesOpenReceiptsFile(t *testing.T) {
	body, err := S3Files{Client: fakeGetter{}, Bucket: "b"}.OpenReceiptsFile(context.Background(), "handoff/p/r.receipts.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(body)
	if string(got) != "handoff/p/r.receipts.jsonl" {
		t.Errorf("got %q", got)
	}
	if _, err := (S3Files{Client: fakeGetter{err: errors.New("denied")}}).OpenReceiptsFile(context.Background(), "k"); err == nil {
		t.Error("want an error")
	}
}
