package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"io"
	"strings"
	"testing"

	"github.com/aws/aws-sdk-go-v2/service/s3"
	s3types "github.com/aws/aws-sdk-go-v2/service/s3/types"

	mr "github.com/quannh0308/ceap/services/internal/models/modelrecipe"
	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

type outputArchive struct {
	fakeCopier
	archives map[string][]byte
}

func (o *outputArchive) GetObject(_ context.Context, in *s3.GetObjectInput, _ ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	body, ok := o.archives[*in.Bucket+"/"+*in.Key]
	if !ok {
		return nil, &s3types.NoSuchKey{}
	}
	return &s3.GetObjectOutput{Body: io.NopCloser(bytes.NewReader(body))}, nil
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

func appScoresTask(t *testing.T, archives map[string][]byte) (*rig, runner.Request) {
	t.Helper()
	g := newRig(t)
	useAppFakes(t, &fakeRoles{}, &outputArchive{archives: archives}, nil)
	g.r.Tasks = map[string]runner.TaskFunc{TaskAppScores: copyAppScores}
	c := runner.CandidateTask{ID: "app", Learner: "own-fit", Backend: mr.BackendSageMaker, Task: TaskAppScores, Family: "fam-one",
		Job: map[string]any{"TrainingJobName": "ceap-test-app-x", "OutputDataConfig": map[string]any{"S3OutputPath": "s3://bkt/app-runs/own-fit-1/run-5/app/output/"}}}
	return g, runner.Request{Op: runner.OpTask, Task: TaskAppScores, Input: mr.FlowInput{RunID: "run-5"}, Candidate: &c}
}

func TestAnAppsScoresAreCopiedWhereTheJudgeReadsEveryCandidate(t *testing.T) {
	g, req := appScoresTask(t, map[string][]byte{appArchiveKey: tarGz(t, map[string]string{
		"scores/calibration.parquet": "CAL", "./scores/test.parquet": "TEST", "model/other.bin": "x"})})
	res, err := g.r.Handle(context.Background(), req)
	want := "sagemaker/fam-one/run-5/candidates/app/scores"
	if err != nil || res.Result["status"] != "fit" || res.Result["scoresKey"] != want {
		t.Fatalf("want a fit with its scoresKey, got %+v %v", res.Result, err)
	}
	if g.lake.s3.Objects[want+"/calibration.parquet"] != "CAL" || g.lake.s3.Objects[want+"/test.parquet"] != "TEST" {
		t.Fatalf("the scores files are copied byte for byte, got %v", keysOf(g.lake.s3.Objects))
	}
}

func TestAnAppThatWroteNoScoresIsAFailedFitWithItsReason(t *testing.T) {
	for name, archives := range map[string]map[string][]byte{
		"no archive":   {},
		"no test file": {appArchiveKey: tarGz(t, map[string]string{"scores/calibration.parquet": "CAL"})},
	} {
		g, req := appScoresTask(t, archives)
		res, err := g.r.Handle(context.Background(), req)
		reason, _ := res.Result["reason"].(string)
		if err != nil || res.Result["status"] != "failed" || !strings.Contains(reason, "wrote no scores/") || !strings.Contains(reason, "scores/test.parquet") || res.Result["scoresKey"] != nil {
			t.Fatalf("%s: want a failed fit naming the missing file, got %+v %v", name, res.Result, err)
		}
	}
}

func keysOf(m map[string]string) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}
