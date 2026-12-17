package dataset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

type fakeMultipartAPI struct {
	pages    []*s3.ListPartsOutput
	markers  []string
	complete *s3.CompleteMultipartUploadInput
	aborted  *s3.AbortMultipartUploadInput
	err      error
}

func (f *fakeMultipartAPI) CreateMultipartUpload(_ context.Context, in *s3.CreateMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	return &s3.CreateMultipartUploadOutput{UploadId: aws.String("up-" + aws.ToString(in.Key))}, f.err
}

func (f *fakeMultipartAPI) ListParts(_ context.Context, in *s3.ListPartsInput, _ ...func(*s3.Options)) (*s3.ListPartsOutput, error) {
	f.markers = append(f.markers, aws.ToString(in.PartNumberMarker))
	if f.err != nil {
		return nil, f.err
	}
	page := f.pages[0]
	f.pages = f.pages[1:]
	return page, nil
}

func (f *fakeMultipartAPI) CompleteMultipartUpload(_ context.Context, in *s3.CompleteMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	f.complete = in
	return &s3.CompleteMultipartUploadOutput{}, f.err
}

func (f *fakeMultipartAPI) AbortMultipartUpload(_ context.Context, in *s3.AbortMultipartUploadInput, _ ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	f.aborted = in
	return &s3.AbortMultipartUploadOutput{}, f.err
}

func TestS3MultipartListsEveryPage(t *testing.T) {
	api := &fakeMultipartAPI{pages: []*s3.ListPartsOutput{
		{Parts: []types.Part{{PartNumber: aws.Int32(1), ETag: aws.String(`"a"`), Size: aws.Int64(64)}}, IsTruncated: aws.Bool(true), NextPartNumberMarker: aws.String("1")},
		{Parts: []types.Part{{PartNumber: aws.Int32(2), ETag: aws.String(`"b"`), Size: aws.Int64(3)}}, IsTruncated: aws.Bool(false)},
	}}
	parts, err := S3Multipart{S3: api, Bucket: "landing"}.ListParts(context.Background(), "k", "up")
	if err != nil {
		t.Fatal(err)
	}
	if len(parts) != 2 || parts[1] != (Part{Number: 2, ETag: `"b"`, Size: 3}) || strings.Join(api.markers, ",") != ",1" {
		t.Fatalf("parts %+v, markers %v", parts, api.markers)
	}
}

func TestS3MultipartCompletesWithTheCheckedList(t *testing.T) {
	api := &fakeMultipartAPI{}
	m := S3Multipart{S3: api, Bucket: "landing"}
	id, err := m.StartUpload(context.Background(), "uploads/a/1/a.csv")
	if err != nil || id != "up-uploads/a/1/a.csv" {
		t.Fatalf("id %q err %v", id, err)
	}
	if err := m.CompleteUpload(context.Background(), "k", "up", []Part{{Number: 1, ETag: "a"}, {Number: 2, ETag: "b"}}); err != nil {
		t.Fatal(err)
	}
	done := api.complete.MultipartUpload.Parts
	if aws.ToString(api.complete.Bucket) != "landing" || len(done) != 2 || aws.ToInt32(done[1].PartNumber) != 2 || aws.ToString(done[1].ETag) != "b" {
		t.Fatalf("complete %+v", api.complete)
	}
	if err := m.AbortUpload(context.Background(), "k", "up"); err != nil || aws.ToString(api.aborted.UploadId) != "up" {
		t.Fatalf("abort %+v %v", api.aborted, err)
	}
}

func TestS3MultipartWrapsErrors(t *testing.T) {
	boom := errors.New("boom")
	m := S3Multipart{S3: &fakeMultipartAPI{err: boom}, Bucket: "landing"}
	_, startErr := m.StartUpload(context.Background(), "k")
	_, listErr := m.ListParts(context.Background(), "k", "up")
	for _, err := range []error{startErr, listErr, m.CompleteUpload(context.Background(), "k", "up", nil), m.AbortUpload(context.Background(), "k", "up")} {
		if !errors.Is(err, boom) {
			t.Errorf("err = %v", err)
		}
	}
}

func TestS3MultipartSignsOnlyTheHostForAnHour(t *testing.T) {
	client := s3.New(s3.Options{Region: "us-east-1", Credentials: credentials.NewStaticCredentialsProvider("AKID", "secret", "")})
	url, err := S3Multipart{Presign: s3.NewPresignClient(client), Bucket: "landing"}.PresignPart(context.Background(), "uploads/a/1/a.csv", "up", 7, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"partNumber=7", "uploadId=up", "X-Amz-Expires=3600", "X-Amz-SignedHeaders=host&"} {
		if !strings.Contains(url, want) {
			t.Errorf("url %s lacks %s", url, want)
		}
	}
}
