package main

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/models/modelrecipe/runner"
)

// TaskAppScores copies a finished app job's scores to where the judge step reads every candidate's scores.
const TaskAppScores = "app_scores"

// scoreWindows are the windows a candidate's scores file covers, as the scores contract names them.
var scoreWindows = []string{"calibration", "test"}

// maxScoreFileBytes bounds one scores file copied out of the app's output archive.
const maxScoreFileBytes = 2 << 30

type scoreObjects interface {
	GetObject(ctx context.Context, in *s3.GetObjectInput, opts ...func(*s3.Options)) (*s3.GetObjectOutput, error)
	partPutter
}

// copyAppScores reads the app job's output archive and writes its scores/{calibration,test}.parquet under the
// candidate's scoresKey. An app that wrote no scores is a failed fit with the reason, judged like any other failure.
func copyAppScores(ctx context.Context, t *runner.TaskInput) (map[string]any, error) {
	c := t.Candidate
	if c == nil || c.Job == nil || c.Family == "" {
		return nil, permanent("the app scores task got no candidate job or family")
	}
	if err := appClients.ready(ctx); err != nil {
		return nil, err
	}
	api, ok := appClients.objects.(scoreObjects)
	if !ok {
		return nil, permanent("the app scores task has no object reader and writer")
	}
	bucket, key, err := appOutputArchive(c.Job)
	if err != nil {
		return nil, err
	}
	fit := map[string]any{"id": c.ID, "learner": c.Learner, "backend": c.Backend}
	scoresKey := fmt.Sprintf("%s/candidates/%s/scores", RunPrefix(c.Family, t.Input.RunID), c.ID)
	sizes, err := copyScoreFiles(ctx, api, bucket, key, os.Getenv(envBucket), scoresKey)
	if err != nil {
		return nil, err
	}
	if missing := missingWindows(sizes); len(missing) > 0 {
		fit["status"] = "failed"
		fit["reason"] = fmt.Sprintf("the app %s wrote no scores/%s.parquet in its job output", c.Learner, strings.Join(missing, ".parquet or scores/"))
		return fit, nil
	}
	fit["status"], fit["scoresKey"] = "fit", scoresKey
	return fit, nil
}

// appOutputArchive is where SageMaker put the job's /opt/ml/output/data: <S3OutputPath><job name>/output/output.tar.gz.
func appOutputArchive(job map[string]any) (bucket, key string, err error) {
	out, _ := job["OutputDataConfig"].(map[string]any)
	path, _ := out["S3OutputPath"].(string)
	name, _ := job["TrainingJobName"].(string)
	u, perr := url.Parse(path)
	if perr != nil || u.Scheme != "s3" || name == "" {
		return "", "", permanent("the app job names no S3 output path and job name")
	}
	return u.Host, strings.TrimPrefix(u.Path, "/") + name + "/output/output.tar.gz", nil
}

// copyScoreFiles streams scores/<window>.parquet out of the output archive into <scoresKey>/<window>.parquet, one entry
// at a time and never a whole file in memory, and returns each copied file's size; a missing archive holds no scores.
// A file copied before a later window turns out missing stays, but the candidate then fails and names no scoresKey.
func copyScoreFiles(ctx context.Context, api scoreObjects, bucket, key, outBucket, scoresKey string) (map[string]int64, error) {
	out, err := api.GetObject(ctx, &s3.GetObjectInput{Bucket: aws.String(bucket), Key: aws.String(key)})
	var missing interface{ ErrorCode() string }
	if errors.As(err, &missing) && (missing.ErrorCode() == "NoSuchKey" || missing.ErrorCode() == "NotFound") {
		return map[string]int64{}, nil
	}
	if err != nil {
		return nil, transient(fmt.Errorf("read the app output %s: %w", key, err))
	}
	defer out.Body.Close()
	zr, err := gzip.NewReader(out.Body)
	if err != nil {
		return nil, permanent("the app output %s is not a gzip archive: %v", key, err)
	}
	return copyScoreEntries(ctx, api, tar.NewReader(zr), key, outBucket, scoresKey)
}

// copyScoreEntries copies each scores/<window>.parquet entry of the archive and skips every other entry.
func copyScoreEntries(ctx context.Context, api partPutter, tr *tar.Reader, key, outBucket, scoresKey string) (map[string]int64, error) {
	sizes := map[string]int64{}
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			return sizes, nil
		}
		if err != nil {
			return nil, permanent("the app output %s is not a tar archive: %v", key, err)
		}
		w, ok := scoreWindow(h.Name)
		if !ok || h.Typeflag != tar.TypeReg || h.Size == 0 {
			continue
		}
		if h.Size > maxScoreFileBytes {
			return nil, permanent("the app's scores/%s.parquet is %d bytes, over the %d a scores file may hold", w, h.Size, maxScoreFileBytes)
		}
		n, err := streamPut(ctx, api, outBucket, scoresKey+"/"+w+".parquet", tr)
		if err != nil {
			return nil, transient(fmt.Errorf("copy the app's scores/%s.parquet: %w", w, err))
		}
		sizes[w] = n
	}
}

func scoreWindow(name string) (string, bool) {
	clean := strings.TrimPrefix(name, "./")
	for _, w := range scoreWindows {
		if clean == "scores/"+w+".parquet" {
			return w, true
		}
	}
	return "", false
}

func missingWindows(sizes map[string]int64) []string {
	var out []string
	for _, w := range scoreWindows {
		if sizes[w] == 0 {
			out = append(out, w)
		}
	}
	return out
}
