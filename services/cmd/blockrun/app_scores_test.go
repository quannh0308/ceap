package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"github.com/aws/aws-sdk-go-v2/aws"
	"io"
	"math/rand"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// outputArchive serves app output archives and records what is written, whole or in parts, keeping only sizes and,
// for small files, the bytes; open builds an archive body on demand, so a test can stream one larger than memory.
type outputArchive struct {
	fakeCopier
	archives map[string][]byte
	open     map[string]func() io.ReadCloser
	written  map[string]string
	sizes    map[string]int64
	maxPart  int
	parts    int
	aborted  int
	complete int
}

func (o *outputArchive) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	if f, ok := o.open[*in.Bucket+"/"+*in.Key]; ok {
		return &s3.GetObjectOutput{Body: f()}, nil
	}
	body, ok := o.archives[*in.Bucket+"/"+*in.Key]
	if !ok {
		return nil, &s3types.NoSuchKey{}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body))}, nil
}

func (o *outputArchive) record(key string, body io.Reader) error {
	if o.written == nil {
		o.written, o.sizes = map[string]string{}, map[string]int64{}
	}
	b, err := io.ReadAll(body)
	o.maxPart = max(o.maxPart, len(b))
	if len(b) < 1<<10 {
		o.written[key] += string(b)
	}
	o.sizes[key] += int64(len(b))
	return err
}

func (o *outputArchive) PutObject(_ context.Context, in *s3.PutObjectInput, _ ...func(*s3.Options)) (*s3.PutObjectOutput, error) {
	return &s3.PutObjectOutput{}, o.record(*in.Bucket+"/"+*in.Key, in.Body)
}

func (o *outputArchive) CreateMultipartUpload(context.Context, *s3.CreateMultipartUploadInput, ...func(*s3.Options)) (*s3.CreateMultipartUploadOutput, error) {
	return &s3.CreateMultipartUploadOutput{UploadId: aws.String("up-1")}, nil
}

func (o *outputArchive) UploadPart(_ context.Context, in *s3.UploadPartInput, _ ...func(*s3.Options)) (*s3.UploadPartOutput, error) {
	o.parts++
	return &s3.UploadPartOutput{ETag: aws.String("e")}, o.record(*in.Bucket+"/"+*in.Key, in.Body)
}

func (o *outputArchive) CompleteMultipartUpload(context.Context, *s3.CompleteMultipartUploadInput, ...func(*s3.Options)) (*s3.CompleteMultipartUploadOutput, error) {
	o.complete++
	return &s3.CompleteMultipartUploadOutput{}, nil
}

func (o *outputArchive) AbortMultipartUpload(context.Context, *s3.AbortMultipartUploadInput, ...func(*s3.Options)) (*s3.AbortMultipartUploadOutput, error) {
	o.aborted++
	return &s3.AbortMultipartUploadOutput{}, nil
}

func tarGz(t *testing.T, files map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	tw := tar.NewWriter(zw)
	for name, body := range files {
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: int64(len(body)), Typeflag: tar.TypeReg}); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write([]byte(body)); err != nil {
			t.Fatal(err)
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

const appArchiveKey = "bkt/app-runs/own-fit-1/run-5/app/output/ceap-test-app-x/output/output.tar.gz"

func appScoresTask(t *testing.T, archives map[string][]byte) (*rig, runner.Request, *outputArchive) {
	t.Helper()
	g := newRig(t)
	o := &outputArchive{archives: archives}
	useAppFakes(t, &fakeRoles{}, o, nil)
	g.r.Tasks = map[string]runner.TaskFunc{TaskAppScores: copyAppScores}
	c := runner.CandidateTask{ID: "app", Learner: "own-fit", Backend: mr.BackendSageMaker, Task: TaskAppScores, Family: "fam-one",
		Job: map[string]any{"TrainingJobName": "ceap-test-app-x", "OutputDataConfig": map[string]any{"S3OutputPath": "s3://bkt/app-runs/own-fit-1/run-5/app/output/"}}}
	return g, runner.Request{Op: runner.OpTask, Task: TaskAppScores, Input: mr.FlowInput{RunID: "run-5"}, Candidate: &c}, o
}

func TestAnAppsScoresAreCopiedWhereTheJudgeReadsEveryCandidate(t *testing.T) {
	g, req, o := appScoresTask(t, map[string][]byte{appArchiveKey: tarGz(t, map[string]string{
		"scores/calibration.parquet": "CAL", "./scores/test.parquet": "TEST", "model/other.bin": "x"})})
	res, err := g.r.Handle(context.Background(), req)
	want := "sagemaker/fam-one/run-5/candidates/app/scores"
	if err != nil || res.Result["status"] != "fit" || res.Result["scoresKey"] != want {
		t.Fatalf("want a fit with its scoresKey, got %+v %v", res.Result, err)
	}
	if o.written[testBucket+"/"+want+"/calibration.parquet"] != "CAL" || o.written[testBucket+"/"+want+"/test.parquet"] != "TEST" {
		t.Fatalf("the scores files are copied byte for byte, got %v", o.written)
	}
}

func TestAnAppThatWroteNoScoresIsAFailedFitWithItsReason(t *testing.T) {
	for name, archives := range map[string]map[string][]byte{
		"no archive":   {},
		"no test file": {appArchiveKey: tarGz(t, map[string]string{"scores/calibration.parquet": "CAL"})},
	} {
		g, req, _ := appScoresTask(t, archives)
		res, err := g.r.Handle(context.Background(), req)
		reason, _ := res.Result["reason"].(string)
		if err != nil || res.Result["status"] != "failed" || !strings.Contains(reason, "wrote no scores/") || !strings.Contains(reason, "scores/test.parquet") || res.Result["scoresKey"] != nil {
			t.Fatalf("%s: want a failed fit naming the missing file, got %+v %v", name, res.Result, err)
		}
	}
}

// zeroArchive streams a tar.gz holding scores/test.parquet and scores/calibration.parquet of n zero bytes each, built
// while it is read, so no test buffer holds the archive or its files.
func zeroArchive(n int64) func() io.ReadCloser {
	return func() io.ReadCloser {
		pr, pw := io.Pipe()
		go func() {
			zw, _ := gzip.NewWriterLevel(pw, gzip.BestSpeed)
			tw := tar.NewWriter(zw)
			for _, name := range []string{"scores/calibration.parquet", "scores/test.parquet"} {
				if err := tw.WriteHeader(&tar.Header{Name: name, Mode: 0o644, Size: n, Typeflag: tar.TypeReg}); err != nil {
					pw.CloseWithError(err)
					return
				}
				if _, err := io.CopyN(tw, zeros{}, n); err != nil {
					pw.CloseWithError(err)
					return
				}
			}
			_ = tw.Close()
			pw.CloseWithError(zw.Close())
		}()
		return pr
	}
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) {
	clear(p)
	return len(p), nil
}

func TestAnArchiveLargerThanTheLambdasMemoryIsCopiedInBoundedParts(t *testing.T) {
	if testing.Short() {
		t.Skip("streams 2.2 GB through gzip")
	}
	const size = int64(1100) << 20
	g, req, o := appScoresTask(t, nil)
	o.open = map[string]func() io.ReadCloser{appArchiveKey: zeroArchive(size)}
	var peak uint64
	done := make(chan struct{})
	go func() {
		var m runtime.MemStats
		for {
			select {
			case <-done:
				return
			default:
				runtime.ReadMemStats(&m)
				peak = max(peak, m.HeapInuse)
				time.Sleep(20 * time.Millisecond)
			}
		}
	}()
	res, err := g.r.Handle(context.Background(), req)
	close(done)
	key := testBucket + "/sagemaker/fam-one/run-5/candidates/app/scores/"
	if err != nil || res.Result["status"] != "fit" || o.sizes[key+"test.parquet"] != size || o.sizes[key+"calibration.parquet"] != size {
		t.Fatalf("want both 1,100 MiB files copied whole, got %+v sizes %v %v", res.Result, o.sizes, err)
	}
	if o.maxPart > streamPartBytes || o.parts < int(2*size/streamPartBytes) {
		t.Fatalf("the copy holds one %d-byte part at a time, got a %d-byte part over %d parts", streamPartBytes, o.maxPart, o.parts)
	}
	if peak > 256<<20 {
		t.Fatalf("copying 2.2 GB of scores held %d MB of heap at once; the Lambda has 1,024 MB", peak>>20)
	}
}

func TestATruncatedArchiveAbortsItsUploadAndWritesNoScores(t *testing.T) {
	noise := make([]byte, 40<<20)
	rand.New(rand.NewSource(1)).Read(noise)
	whole := tarGz(t, map[string]string{"scores/calibration.parquet": string(noise)})
	g, req, o := appScoresTask(t, map[string][]byte{appArchiveKey: whole[:30<<20]})
	if _, err := g.r.Handle(context.Background(), req); err == nil {
		t.Fatal("a truncated archive must fail the copy")
	}
	if o.parts < 1 || o.aborted != 1 || o.complete != 0 {
		t.Fatalf("the open upload must be aborted, not completed: parts %d, aborted %d, completed %d", o.parts, o.aborted, o.complete)
	}
}
