package source

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

type fakeS3 struct {
	source     []types.Object
	landed     map[string]int64
	parts      []types.Part
	written    map[string]string
	copies     []string
	errs       map[string]error
	uploads    []types.MultipartUpload
	aborted    []string
	completed  []types.CompletedPart
	owners     []string
	pageSize   int
	listInputs int
}

func (f *fakeS3) fail(op string) error { return f.errs[op] }

func (f *fakeS3) ListObjectsV2(_ context.Context, in *s3.ListObjectsV2Input, _ ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	f.listInputs++
	f.owners = append(f.owners, aws.ToString(in.ExpectedBucketOwner))
	if aws.ToString(in.Bucket) == "landing" {
		size, ok := f.landed[aws.ToString(in.Prefix)]
		if !ok {
			return &s3.ListObjectsV2Output{}, nil
		}
		return &s3.ListObjectsV2Output{Contents: []types.Object{{Key: in.Prefix, Size: aws.Int64(size)}}}, nil
	}
	if err := f.fail("list"); err != nil {
		return nil, err
	}
	start := 0
	if in.ContinuationToken != nil {
		start = len(aws.ToString(in.ContinuationToken))
	}
	end := min(len(f.source), start+max(f.pageSize, 1))
	if in.MaxKeys != nil {
		end = min(end, start+int(aws.ToInt32(in.MaxKeys)))
	}
	out := &s3.ListObjectsV2Output{Contents: f.source[start:end], IsTruncated: aws.Bool(end < len(f.source))}
	if end < len(f.source) {
		out.NextContinuationToken = aws.String(strings.Repeat("x", end))
	}
	return out, nil
}

func (f *fakeS3) HeadObject(context.Context, *s3.HeadObjectInput, ...func(*s3.Options)) (*s3.HeadObjectOutput, error) {
	return &s3.HeadObjectOutput{}, f.fail("head")
}

func (f *fakeS3) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	body, _ := io.ReadAll(in.Body)
	f.written[aws.ToString(in.Key)] = string(body)
	return &s3.PutObjectOutput{}, f.fail("put")
}

func (f *fakeS3) CopyObject(_ context.Context, in *s3.CopyObjectInput, _ ...func(*s3.Options)) (*s3.CopyObjectOutput, error) {
	f.copies = append(f.copies, aws.ToString(in.CopySource)+" if "+aws.ToString(in.CopySourceIfMatch)+" owner "+aws.ToString(in.ExpectedSourceBucketOwner))
	return &s3.CopyObjectOutput{}, f.fail("copy")
}

func (f *fakeS3) CreateMultipartUpload(_ context.Context, in *s3.CreateMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	if in.ChecksumType != types.ChecksumTypeFullObject {
		return nil, errors.New("want a full-object checksum")
	}
	return &s3.CreateMultipartUploadOutput{UploadId: aws.String("up-" + aws.ToString(in.Key))}, f.fail("create")
}

func (f *fakeS3) UploadPartCopy(_ context.Context, in *s3.UploadPartCopyInput, _ ...func(*s3.Options)) (*s3.UploadPartCopyOutput, error) {
	f.copies = append(f.copies, aws.ToString(in.CopySource)+" "+aws.ToString(in.CopySourceRange)+" "+aws.ToString(in.UploadId))
	return &s3.UploadPartCopyOutput{}, f.fail("part")
}

func (f *fakeS3) ListParts(context.Context, *s3.ListPartsInput, ...func(*s3.Options)) (*s3.ListPartsOutput, error) {
	return &s3.ListPartsOutput{Parts: f.parts}, f.fail("parts")
}

func (f *fakeS3) CompleteMultipartUpload(_ context.Context, in *s3.CompleteMultipartUploadInput, _ ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	f.completed = in.MultipartUpload.Parts
	f.landed[aws.ToString(in.Key)] = f.landed["after-complete"]
	return &s3.CompleteMultipartUploadOutput{}, f.fail("complete")
}

func (f *fakeS3) ListMultipartUploads(context.Context, *s3.ListMultipartUploadsInput, ...func(*s3.Options)) (*s3.ListMultipartUploadsOutput, error) {
	return &s3.ListMultipartUploadsOutput{Uploads: f.uploads}, f.fail("uploads")
}

func (f *fakeS3) AbortMultipartUpload(_ context.Context, in *s3.AbortMultipartUploadInput, _ ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	f.aborted = append(f.aborted, aws.ToString(in.UploadId))
	return &s3.AbortMultipartUploadOutput{}, f.fail("abort")
}

func newFake() *fakeS3 {
	return &fakeS3{landed: map[string]int64{}, written: map[string]string{}, errs: map[string]error{}}
}

func newCopier(f *fakeS3) Copier {
	now := time.Date(2026, 12, 16, 22, 0, 0, 0, time.UTC)
	return Copier{S3: f, Landing: "landing", Account: "945304529654", StageRegion: "us-east-1", MaxObjects: 10, ListBudget: time.Minute, Now: func() time.Time { return now }}
}

func object(key string, size int64) types.Object {
	return types.Object{Key: aws.String(key), Size: aws.Int64(size), ETag: aws.String(`"e-` + key + `"`)}
}

var noaa = Source{ID: "noaa", Kind: KindS3, Bucket: "noaa-ghcn-pds", Prefix: "csv/by_year/", Access: AccessOpen, Region: "us-east-1"}

func TestCheckAccessNamesTheMissingRight(t *testing.T) {
	f := newFake()
	f.source = []types.Object{object("csv/by_year/1800.csv", 10)}
	if got := newCopier(f).CheckAccess(context.Background(), noaa); !got.OK || got.SampleKey != "csv/by_year/1800.csv" || len(got.Problems) != 0 {
		t.Fatalf("check %+v", got)
	}
	f.errs["head"] = &smithy.GenericAPIError{Code: "Forbidden"}
	if got := newCopier(f).CheckAccess(context.Background(), noaa); got.OK || !strings.Contains(got.Problems[0], "may not read csv/by_year/1800.csv: the bucket owner must allow s3:GetObject") {
		t.Fatalf("head %+v", got)
	}
	f.errs["list"] = &smithy.GenericAPIError{Code: "AccessDenied"}
	if got := newCopier(f).CheckAccess(context.Background(), noaa); got.OK || !strings.Contains(got.Problems[0], "s3:ListBucket on the bucket with the s3:prefix condition") {
		t.Fatalf("list %+v", got)
	}
	f.errs["list"] = &smithy.GenericAPIError{Code: "NoSuchBucket"}
	if got := newCopier(f).CheckAccess(context.Background(), noaa); got.Problems[0] != "the bucket does not exist" {
		t.Fatalf("missing %+v", got)
	}
	f.errs["list"] = errors.New("timeout")
	if got := newCopier(f).CheckAccess(context.Background(), noaa); !strings.Contains(got.Problems[0], "could not list") {
		t.Fatalf("other %+v", got)
	}
	f.errs, f.source = map[string]error{}, nil
	if got := newCopier(f).CheckAccess(context.Background(), noaa); got.Problems[0] != "no object under noaa-ghcn-pds/csv/by_year/" {
		t.Fatalf("empty %+v", got)
	}
}

func TestListSourcePagesPlansAndWritesTheManifest(t *testing.T) {
	f := newFake()
	f.pageSize = 2
	f.source = []types.Object{object("csv/by_year/1800.csv", 10), object("csv/by_year/1801.csv", PartSize+5), object("csv/by_year/notes.txt", 1)}
	got, err := newCopier(f).ListSource(context.Background(), noaa, "weather", 2)
	if err != nil {
		t.Fatal(err)
	}
	if got.Objects != 2 || got.Format != "csv" || got.Items != 3 || got.Completes != 1 || got.DataURI != "s3://landing/imports/weather/2/data/" {
		t.Fatalf("listing %+v", got)
	}
	var items []Item
	if err := json.Unmarshal([]byte(f.written["imports/weather/2/_plan/items.json"]), &items); err != nil || items[1].UploadID != "up-imports/weather/2/data/1801.csv" {
		t.Fatalf("items %v %v", items, err)
	}
	if !strings.Contains(f.written["imports/weather/2/_manifest.json"], `"etag":"\"e-csv/by_year/1800.csv\""`) || f.written["imports/weather/2/_plan/completes.json"] == "" {
		t.Fatalf("written %v", f.written)
	}
}

func TestListSourceErrors(t *testing.T) {
	f := newFake()
	f.errs["list"] = errors.New("boom")
	if _, err := newCopier(f).ListSource(context.Background(), noaa, "w", 1); err == nil {
		t.Fatal("want list error")
	}
	f = newFake()
	f.source = []types.Object{object("csv/by_year/a.csv", 1), object("csv/by_year/b.parquet", 1)}
	if _, err := newCopier(f).ListSource(context.Background(), noaa, "w", 1); !errors.Is(err, ErrMixed) {
		t.Fatalf("mixed %v", err)
	}
	f.source = []types.Object{object("csv/by_year/a.csv", MaxObjectBytes+1)}
	if _, err := newCopier(f).ListSource(context.Background(), noaa, "w", 1); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("large %v", err)
	}
	f.source = []types.Object{object("csv/by_year/a.csv", PartSize+1)}
	f.errs["create"] = errors.New("denied")
	if _, err := newCopier(f).ListSource(context.Background(), noaa, "w", 1); err == nil || !strings.Contains(err.Error(), "open the upload") {
		t.Fatalf("create %v", err)
	}
	f.errs = map[string]error{"put": errors.New("denied")}
	if _, err := newCopier(f).ListSource(context.Background(), noaa, "w", 1); err == nil || !strings.Contains(err.Error(), "write imports/w/1/") {
		t.Fatalf("put %v", err)
	}
}

func TestListSourceStopsOnAnEndlessPrefix(t *testing.T) {
	f := newFake()
	f.pageSize = 1
	for range 50 {
		f.source = append(f.source, object("csv/by_year/a.csv", 1))
	}
	if _, err := newCopier(f).ListSource(context.Background(), noaa, "w", 1); !errors.Is(err, ErrTooMany) {
		t.Fatalf("err %v", err)
	}
	c := newCopier(f)
	c.MaxObjects, c.ListBudget = 100, -time.Second
	if _, err := c.ListSource(context.Background(), noaa, "w", 1); !errors.Is(err, ErrListTooSlow) {
		t.Fatalf("err %v", err)
	}
}

func TestCopyItemsPinsTheETagAndSkipsLandedObjects(t *testing.T) {
	f := newFake()
	s := Source{Bucket: "acme", OwnerAccount: "111122223333"}
	f.landed["imports/d/1/data/done.csv"] = 7
	items := []Item{
		{Op: "copy", Key: "in/a b+c.csv", ETag: `"e1"`, Dest: "imports/d/1/data/a b+c.csv", Size: 3},
		{Op: "copy", Key: "in/done.csv", ETag: `"e2"`, Dest: "imports/d/1/data/done.csv", Size: 7},
		{Op: "part", Key: "in/big.csv", ETag: `"e3"`, Dest: "imports/d/1/data/big.csv", Part: 2, Range: "bytes=5-9", UploadID: "u"},
	}
	if err := newCopier(f).CopyItems(context.Background(), s, items); err != nil {
		t.Fatal(err)
	}
	want := []string{`acme/in/a%20b%2Bc.csv if "e1" owner 111122223333`, "acme/in/big.csv bytes=5-9 u"}
	if strings.Join(f.copies, "|") != strings.Join(want, "|") {
		t.Fatalf("copies %v", f.copies)
	}
	f.errs["copy"] = &smithy.GenericAPIError{Code: "PreconditionFailed"}
	if err := newCopier(f).CopyItems(context.Background(), s, items[:1]); !errors.Is(err, ErrSourceChanged) || !strings.Contains(err.Error(), "in/a b+c.csv") {
		t.Fatalf("err %v", err)
	}
	f.errs["part"] = errors.New("slow down")
	if err := newCopier(f).CopyItems(context.Background(), s, items[2:]); err == nil || errors.Is(err, ErrSourceChanged) {
		t.Fatalf("err %v", err)
	}
}

func TestCompleteUploadChecksEveryPart(t *testing.T) {
	f := newFake()
	cm := Complete{Key: "in/big.csv", Dest: "imports/d/1/data/big.csv", Size: PartSize + 5, Parts: 2, PartSize: PartSize, UploadID: "u"}
	f.parts = []types.Part{{PartNumber: aws.Int32(2), Size: aws.Int64(5), ETag: aws.String("b")}, {PartNumber: aws.Int32(1), Size: aws.Int64(PartSize), ETag: aws.String("a")}}
	f.landed["after-complete"] = cm.Size
	if err := newCopier(f).CompleteUpload(context.Background(), cm); err != nil {
		t.Fatal(err)
	}
	if len(f.completed) != 2 || aws.ToString(f.completed[0].ETag) != "a" {
		t.Fatalf("completed %+v", f.completed)
	}
	if err := newCopier(f).CompleteUpload(context.Background(), cm); err != nil || len(f.completed) != 2 {
		t.Fatalf("a landed object is not completed again: %v", err)
	}
	delete(f.landed, cm.Dest)
	f.parts = f.parts[1:]
	if err := newCopier(f).CompleteUpload(context.Background(), cm); !errors.Is(err, ErrPartMissing) || !strings.Contains(err.Error(), "1 of 2 parts") {
		t.Fatalf("missing %v", err)
	}
	f.parts = []types.Part{{PartNumber: aws.Int32(1), Size: aws.Int64(4)}, {PartNumber: aws.Int32(2), Size: aws.Int64(5)}}
	if err := newCopier(f).CompleteUpload(context.Background(), cm); !errors.Is(err, ErrPartMissing) || !strings.Contains(err.Error(), "part 1") {
		t.Fatalf("short %v", err)
	}
	f.parts = []types.Part{{PartNumber: aws.Int32(1), Size: aws.Int64(PartSize)}, {PartNumber: aws.Int32(2), Size: aws.Int64(5)}}
	f.landed["after-complete"] = 3
	if err := newCopier(f).CompleteUpload(context.Background(), cm); !errors.Is(err, ErrPartMissing) {
		t.Fatalf("size %v", err)
	}
	delete(f.landed, cm.Dest)
	f.errs["complete"] = errors.New("boom")
	if err := newCopier(f).CompleteUpload(context.Background(), cm); err == nil {
		t.Fatal("want complete error")
	}
	f.errs["parts"] = errors.New("boom")
	if err := newCopier(f).CompleteUpload(context.Background(), cm); err == nil {
		t.Fatal("want parts error")
	}
}

func TestAbortUploadsEndsEveryOpenUploadOfTheImport(t *testing.T) {
	f := newFake()
	f.uploads = []types.MultipartUpload{{Key: aws.String("imports/d/1/data/a"), UploadId: aws.String("u1")}, {Key: aws.String("imports/d/1/data/b"), UploadId: aws.String("u2")}}
	if n, err := newCopier(f).AbortUploads(context.Background(), "d", 1); err != nil || n != 2 || strings.Join(f.aborted, ",") != "u1,u2" {
		t.Fatalf("n %d %v %v", n, err, f.aborted)
	}
	f.errs["abort"] = errors.New("boom")
	if _, err := newCopier(f).AbortUploads(context.Background(), "d", 1); err == nil {
		t.Fatal("want abort error")
	}
	f.errs["uploads"] = errors.New("boom")
	if _, err := newCopier(f).AbortUploads(context.Background(), "d", 1); err == nil {
		t.Fatal("want list error")
	}
}
