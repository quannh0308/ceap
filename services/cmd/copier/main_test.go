package main

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/ingest/source"
)

type emptyS3 struct{ source.S3API }

func (emptyS3) ListObjectsV2(context.Context, *s3.ListObjectsV2Input, ...func(*s3.Options)) (*s3.ListObjectsV2Output, error) {
	return &s3.ListObjectsV2Output{}, nil
}

func (emptyS3) ListMultipartUploads(context.Context, *s3.ListMultipartUploadsInput, ...func(*s3.Options)) (*s3.ListMultipartUploadsOutput, error) {
	return &s3.ListMultipartUploadsOutput{}, nil
}

func (emptyS3) GetObject(context.Context, *s3.GetObjectInput, ...func(*s3.Options)) (*s3.GetObjectOutput, error) {
	return nil, source.ErrNoObjects
}

func TestHandlerRoutesEachOp(t *testing.T) {
	h := newHandler(source.Copier{S3: emptyS3{}, Landing: "l", MaxObjects: 5, ListBudget: time.Minute, Now: time.Now}, emptyS3{}, source.Rates{}, logs{})
	ctx := context.Background()
	if got, err := h(ctx, event{Op: "check", Source: source.Source{Bucket: "b"}}); err != nil || got.Check == nil || got.Check.OK {
		t.Fatalf("check %+v %v", got, err)
	}
	if _, err := h(ctx, event{Op: "list", Source: source.Source{Bucket: "b"}, Dataset: "d", Version: 1}); !errors.Is(err, source.ErrNoObjects) {
		t.Fatalf("list %v", err)
	}
	if _, err := h(ctx, event{Op: "copy"}); err != nil {
		t.Fatalf("copy %v", err)
	}
	if _, err := h(ctx, event{Op: "complete", Complete: source.Complete{Dest: "k", Size: -1}}); err != nil {
		t.Fatalf("complete %v", err)
	}
	if got, err := h(ctx, event{Op: "abort", Dataset: "d", Version: 1}); err != nil || got.Aborted != 0 {
		t.Fatalf("abort %+v %v", got, err)
	}
	if _, err := h(ctx, event{Op: "verify", Dataset: "d", Version: 1}); err != nil {
		t.Fatalf("verify with no SHA-256 given: %v", err)
	}
	if _, err := h(ctx, event{Op: "size", Prefix: "imports/d/1/data/", Format: "parquet"}); !errors.Is(err, source.ErrNoObjects) {
		t.Fatalf("size %v", err)
	}
	if _, err := h(ctx, event{Op: "read"}); !errors.Is(err, errUnknownOp) {
		t.Fatalf("unknown %v", err)
	}
}

func TestReadRates(t *testing.T) {
	got := readRates(func(string) string {
		return `{"parquet":130000,"csv":4900,"table":50000,"targetHours":2,"maxWorkers":10}`
	})
	if got.Parquet != 130000 || got.MaxWorkers != 10 || readRates(func(string) string { return "" }) != (source.Rates{}) {
		t.Fatalf("rates %+v", got)
	}
}

func TestReadMaxObjects(t *testing.T) {
	if readMaxObjects(func(string) string { return "" }) != source.DefaultMax || readMaxObjects(func(string) string { return "7" }) != 7 {
		t.Fatal("max objects")
	}
}

func TestNameErrorMarksAChangedSource(t *testing.T) {
	var changed *SourceChanged
	if err := nameError(fmt.Errorf("%w: in/a.csv", source.ErrSourceChanged)); !errors.As(err, &changed) || err.Error() != "a source object changed during the import: in/a.csv" {
		t.Fatalf("err %v", err)
	}
	if err := nameError(errors.New("slow down")); errors.As(err, &changed) {
		t.Fatalf("err %v", err)
	}
}

func TestLogRunsAimAtTheirOwnTargetMinutes(t *testing.T) {
	env := map[string]string{"CEAP_LOGS_TARGET_MINUTES": "15", "CEAP_LOGS_LINES_PER_WORKER_SECOND": "5000"}
	got := readLogs(func(k string) string { return env[k] }, nil, nil, source.Rates{TargetHours: 2, MaxWorkers: 20})
	if got.unpack.Rate.TargetHours != 0.25 || got.unpack.Rate.RowsPerWorkerSecond != 5000 || got.unpack.Rate.MaxWorkers != 20 {
		t.Fatalf("rate %+v", got.unpack.Rate)
	}
	if readLogs(func(string) string { return "" }, nil, nil, source.Rates{TargetHours: 2}).unpack.Rate.TargetHours != 2 {
		t.Fatal("without the setting a log run aims at the Glue target")
	}
}
