package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/aws/aws-lambda-go/lambda"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/dynamodb"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/quannh0308/ceap/services/internal/ingest/estimate"
	"github.com/quannh0308/ceap/services/internal/ingest/logrun"
	"github.com/quannh0308/ceap/services/internal/ingest/source"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

type event struct {
	Op       string          `json:"op"`
	Source   source.Source   `json:"source"`
	Dataset  string          `json:"dataset"`
	Version  int             `json:"version"`
	Items    []source.Item   `json:"items"`
	Complete source.Complete `json:"complete"`
	SHA256   string          `json:"sha256"`
	Prefix   string          `json:"prefix"`
	Format   string          `json:"format"`
	Run      int             `json:"run"`
}

type result struct {
	Check   *source.Check     `json:"check,omitempty"`
	Listing *source.Listing   `json:"listing,omitempty"`
	Aborted int               `json:"aborted"`
	Sizing  *source.Sizing    `json:"sizing,omitempty"`
	Input   *logrun.Input     `json:"input,omitempty"`
	Commit  *logrun.Committed `json:"commit,omitempty"`
}

// logs are the log-run ops: list new files as the copier, unpack and commit as the ingest role.
type logs struct {
	store      logrun.Store
	unpack     logrun.Unpacker
	overlap    time.Duration
	maxObjects int
	now        func() time.Time
}

func (l logs) list(ctx context.Context, c source.Copier, e event) (result, error) {
	bm, err := l.store.ReadBookmark(ctx, e.Dataset)
	if err != nil {
		return result{}, err
	}
	seen, _, err := l.store.ReadLedger(ctx, e.Dataset, l.now(), l.overlap)
	if err != nil {
		return result{}, err
	}
	f := source.LogFilter{Seen: seen, MaxObjects: l.maxObjects}
	if !bm.LastModified.IsZero() {
		f.Since = bm.LastModified.Add(-l.overlap)
	}
	got, err := c.ListLogs(ctx, e.Source, e.Dataset, e.Run, f)
	return result{Listing: &got}, err
}

var errUnknownOp = errors.New("unknown copier op")

// SourceChanged names a copy that found a newer source object, so the workflow fails it without a retry.
type SourceChanged struct{ msg string }

func (e *SourceChanged) Error() string { return e.msg }

func nameError(err error) error {
	if errors.Is(err, source.ErrSourceChanged) {
		return &SourceChanged{msg: err.Error()}
	}
	return err
}

func newHandler(c source.Copier, landed source.ObjectReader, rates source.Rates, lg logs) func(context.Context, event) (result, error) {
	return func(ctx context.Context, e event) (result, error) {
		switch e.Op {
		case "loglist":
			return lg.list(ctx, c, e)
		case "unpack":
			got, err := lg.unpack.Unpack(ctx, e.Dataset, e.Run)
			return result{Input: &got}, err
		case "logcommit":
			cm := logrun.Committer{Store: lg.store, Files: lg.unpack, Overlap: lg.overlap, Now: lg.now}
			got, err := cm.Commit(ctx, e.Dataset, e.Run)
			return result{Commit: &got}, err
		case "check":
			got := c.CheckAccess(ctx, e.Source)
			return result{Check: &got}, nil
		case "list":
			got, err := c.ListSource(ctx, e.Source, e.Dataset, e.Version)
			return result{Listing: &got}, err
		case "copy":
			return result{}, nameError(c.CopyItems(ctx, e.Source, e.Items))
		case "complete":
			return result{}, c.CompleteUpload(ctx, e.Complete)
		case "verify":
			return result{}, source.VerifySHA256(ctx, landed, c.Landing, e.Dataset, e.Version, e.SHA256)
		case "size":
			got, err := source.SizeVersion(ctx, landed, c.Landing, e.Prefix, e.Format, rates)
			return result{Sizing: &got}, err
		case "abort":
			n, err := c.AbortUploads(ctx, e.Dataset, e.Version)
			return result{Aborted: n}, err
		}
		return result{}, fmt.Errorf("%w %q", errUnknownOp, e.Op)
	}
}

func readMaxObjects(getenv func(string) string) int {
	n, err := strconv.Atoi(getenv("CEAP_IMPORT_MAX_OBJECTS"))
	if err != nil || n < 1 {
		return source.DefaultMax
	}
	return n
}

func readInt(getenv func(string) string, name string, fallback int64) int64 {
	n, err := strconv.ParseInt(getenv(name), 10, 64)
	if err != nil || n < 1 {
		return fallback
	}
	return n
}

func readLogs(getenv func(string) string, client *s3.Client, db *dynamodb.Client, rates source.Rates) logs {
	landing, account := getenv("CEAP_LANDING_BUCKET"), getenv("CEAP_ACCOUNT")
	target := float64(readInt(getenv, "CEAP_LOGS_TARGET_MINUTES", int64(rates.TargetHours*60))) / 60
	lineRate := estimate.Rates{RowsPerWorkerSecond: float64(readInt(getenv, "CEAP_LOGS_LINES_PER_WORKER_SECOND", 4_500)), TargetHours: target, MaxWorkers: rates.MaxWorkers}
	return logs{
		store:      logrun.Store{Client: db, Table: getenv("CEAP_TABLE_NAME"), Sleep: time.Sleep},
		unpack:     logrun.Unpacker{S3: client, Landing: landing, Account: account, TempDir: os.TempDir(), ArchiveMax: readInt(getenv, "CEAP_LOGS_ARCHIVE_MAX_BYTES", logrun.DefaultArchiveMax), PartBytes: logrun.PartBytes, Rate: lineRate},
		overlap:    time.Duration(readInt(getenv, "CEAP_LOGS_OVERLAP_MINUTES", 60)) * time.Minute,
		maxObjects: int(readInt(getenv, "CEAP_LOGS_MAX_OBJECTS", source.DefaultMaxLogs)),
		now:        time.Now,
	}
}

func readRates(getenv func(string) string) source.Rates {
	var r source.Rates
	if raw := getenv("CEAP_GLUE_RATES"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &r); err != nil {
			log.Fatalf("start copier: CEAP_GLUE_RATES: %v", err)
		}
	}
	return r
}

func main() {
	obs.Install(os.Stdout)
	ctx := context.Background()
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		log.Fatalf("start copier: %v", err)
	}
	client := s3.NewFromConfig(awsCfg)
	transport, _ := http.DefaultTransport.(*http.Transport)
	fetch := &source.Fetcher{HTTP: source.NewSafeClient(net.DefaultResolver, transport.Clone()), S3: client,
		Landing: os.Getenv("CEAP_LANDING_BUCKET"), Account: os.Getenv("CEAP_ACCOUNT")}
	c := source.Copier{
		S3: client, Fetch: fetch, Landing: os.Getenv("CEAP_LANDING_BUCKET"), Account: os.Getenv("CEAP_ACCOUNT"),
		StageRegion: awsCfg.Region, MaxObjects: readMaxObjects(os.Getenv), ListBudget: 10 * time.Minute, Now: time.Now,
	}
	rates := readRates(os.Getenv)
	lambda.Start(newHandler(c, client, rates, readLogs(os.Getenv, client, dynamodb.NewFromConfig(awsCfg), rates)))
}
