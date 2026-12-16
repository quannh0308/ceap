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
	StatusHeldOut     = "held_out"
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

type ActionRecord struct {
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
	PSuccess   *float64 `json:"p_success"`
	Cost       *float64 `json:"cost"`
	EV         *float64 `json:"ev"`
	PersonKey  *string  `json:"person_key"`
	Arm        *string  `json:"arm"`
	Score      *float64 `json:"score,omitempty"`
	HoldStatus *string  `json:"hold_status,omitempty"`
}

func NewProposalWriter(client FirehoseAPI, stream string, sleep func(context.Context, time.Duration) error) *ProposalWriter {
	return &ProposalWriter{client: client, stream: stream, sleep: sleep}
}

func (w *ProposalWriter) WriteProposals(ctx context.Context, run RunRef, props []Proposal, chosenAt time.Time) error {
	items := make([]any, len(props))
	for i := range props {
		items[i] = BuildActionRecord(run, props[i], chosenAt)
	}
	if err := w.SendRecords(ctx, items); err != nil {
		return fmt.Errorf("write proposals of run %s: %w", run.RunID, err)
	}
	return nil
}

func (w *ProposalWriter) SendRecords(ctx context.Context, items []any) error {
	records := make([]types.Record, len(items))
	for i, item := range items {
		data, err := json.Marshal(item)
		if err != nil {
			return fmt.Errorf("encode record %d: %w", i, err)
		}
		records[i] = types.Record{Data: append(data, '\n')}
	}
	for start := 0; start < len(records); start += FirehoseBatchSize {
		if err := w.sendBatch(ctx, records[start:min(start+FirehoseBatchSize, len(records))]); err != nil {
			return fmt.Errorf("send to %s: %w", w.stream, err)
		}
	}
	return nil
}

func FormatTimestamp(t time.Time) string { return t.UTC().Format(firehoseTimestamp) }

func BuildActionRecord(run RunRef, p Proposal, chosenAt time.Time) ActionRecord {
	rec := ActionRecord{
		RunID: run.RunID, Program: run.ProgramID, GapID: p.GapID, Subject: p.Subject, Kind: p.Kind,
		Status: StatusProposed, Confidence: p.Confidence, DryRun: run.Mode != ModeLive, ChosenAt: FormatTimestamp(chosenAt),
	}
	if !rec.DryRun {
		rec.Status, rec.Arm = StatusSkipped, aws.String(string(ArmTreated))
	}
	if !rec.DryRun && p.Arm == ArmChallenger {
		rec.Arm = aws.String(string(ArmChallenger))
	}
	if !rec.DryRun && p.Arm == ArmHoldout {
		rec.Status, rec.Arm = StatusHeldOut, aws.String(string(ArmHoldout))
	}
	if p.Note != "" {
		rec.Note = aws.String(p.Note)
	}
	if c := p.Choice; c != nil && c.Index >= 0 {
		rec.PSuccess, rec.Cost, rec.EV = aws.Float64(c.Chosen.PSuccess), aws.Float64(c.Chosen.Cost), aws.Float64(c.Chosen.EV)
	}
	if p.Kind == kindHold && rec.PSuccess != nil {
		rec.Score = rec.PSuccess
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
