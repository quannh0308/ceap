package chooser

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/firehose"
	"github.com/aws/aws-sdk-go-v2/service/firehose/types"
)

const (
	FirehoseBatchSize = 500
	FirehoseRetries   = 3
	StatusProposed    = "proposed"
	StatusSkipped     = "skipped_no_executor"
	ModeLive          = "live"
	firehoseTimestamp = "2006-01-02T15:04:05.000Z"
	retryBackoff      = 200 * time.Millisecond
)

var ErrWriteFailed = errors.New("write_failed")

type FirehoseAPI interface {
	PutRecordBatch(ctx context.Context, in *firehose.PutRecordBatchInput, opts ...func(*firehose.Options)) (*firehose.PutRecordBatchOutput, error)
}

type ProposalWriter struct {
	client FirehoseAPI
	stream string
	sleep  func(context.Context, time.Duration) error
}

type actionRecord struct {
	RunID      string   `json:"run_id"`
	Program    string   `json:"program"`
	GapID      string   `json:"gap_id"`
	Subject    string   `json:"subject"`
	Kind       string   `json:"kind"`
	Note       *string  `json:"note"`
	Status     string   `json:"status"`
	ActionID   *string  `json:"action_id"`
	Confidence *float64 `json:"confidence"`
	DryRun     bool     `json:"dry_run"`
	ChosenAt   string   `json:"chosen_at"`
	ExecutedAt *string  `json:"executed_at"`
}

func NewProposalWriter(client FirehoseAPI, stream string, sleep func(context.Context, time.Duration) error) *ProposalWriter {
	return &ProposalWriter{client: client, stream: stream, sleep: sleep}
}

func (w *ProposalWriter) WriteProposals(ctx context.Context, run RunRef, props []Proposal, chosenAt time.Time) error {
	records := make([]types.Record, len(props))
	for i, p := range props {
		data, err := json.Marshal(buildActionRecord(run, p, chosenAt))
		if err != nil {
			return fmt.Errorf("encode proposal %s: %w", p.GapID, err)
		}
		records[i] = types.Record{Data: append(data, '\n')}
	}
	for start := 0; start < len(records); start += FirehoseBatchSize {
		batch := records[start:min(start+FirehoseBatchSize, len(records))]
		if err := w.sendBatch(ctx, batch); err != nil {
			return fmt.Errorf("write proposals of run %s: %w", run.RunID, err)
		}
	}
	return nil
}

func buildActionRecord(run RunRef, p Proposal, chosenAt time.Time) actionRecord {
	rec := actionRecord{
		RunID: run.RunID, Program: run.ProgramID, GapID: p.GapID, Subject: p.Subject, Kind: p.Kind,
		Status: StatusProposed, Confidence: p.Confidence, DryRun: run.Mode != ModeLive, ChosenAt: chosenAt.UTC().Format(firehoseTimestamp),
	}
	if !rec.DryRun {
		rec.Status = StatusSkipped
	}
	if p.Note != "" {
		rec.Note = aws.String(p.Note)
	}
	return rec
}

func (w *ProposalWriter) sendBatch(ctx context.Context, batch []types.Record) error {
	pending := batch
	var last error
	for attempt := 0; attempt <= FirehoseRetries; attempt++ {
		if attempt > 0 {
			if err := w.sleep(ctx, retryBackoff*time.Duration(attempt)); err != nil {
				return fmt.Errorf("%w: %w", ErrWriteFailed, err)
			}
		}
		out, err := w.client.PutRecordBatch(ctx, &firehose.PutRecordBatchInput{DeliveryStreamName: aws.String(w.stream), Records: pending})
		if err != nil {
			last = err
			continue
		}
		if aws.ToInt32(out.FailedPutCount) == 0 {
			return nil
		}
		if pending = collectFailed(pending, out.RequestResponses); len(pending) == 0 {
			return nil
		}
		last = fmt.Errorf("%d records failed", len(pending))
	}
	return fmt.Errorf("%w after %d retries: %w", ErrWriteFailed, FirehoseRetries, last)
}

func collectFailed(sent []types.Record, results []types.PutRecordBatchResponseEntry) []types.Record {
	var failed []types.Record
	for i, r := range results {
		if r.ErrorCode != nil && i < len(sent) {
			failed = append(failed, sent[i])
		}
	}
	return failed
}
