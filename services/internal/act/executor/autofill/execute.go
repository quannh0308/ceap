package autofill

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const (
	EventBatchSize      = 100
	StatusExecuted      = store.StatusExecuted
	StatusBelowThresh   = "below_threshold"
	actionIDLength      = 26
	eventActionExecuted = "ActionExecuted"
	eventResultCaptured = "ResultCaptured"
)

type FillWriter interface {
	PutActions(ctx context.Context, items []store.Action) (int, error)
	PutResults(ctx context.Context, rows []result.Row) error
	PutActionRecords(ctx context.Context, records []chooser.ActionRecord) error
	EmitBatch(ctx context.Context, detailType, kind string, ids []string, run store.Run) error
}

type FillSummary struct {
	RunID          string `json:"runId"`
	Kind           string `json:"kind"`
	Executed       int    `json:"executed"`
	BelowThreshold int    `json:"belowThreshold"`
	NewItems       int    `json:"newItems"`
}

type fillBatch struct {
	actions []store.Action
	results []result.Row
	records []chooser.ActionRecord
	ids     []string
}

func ActionID(runID, gapID, kind string) string {
	sum := sha256.Sum256([]byte(runID + "\n" + gapID + "\n" + kind))
	return hex.EncodeToString(sum[:])[:actionIDLength]
}

func ExecuteFills(ctx context.Context, run store.Run, props []chooser.Proposal, kind string, minConfidence float64, w FillWriter, now time.Time) (FillSummary, error) {
	b := splitFills(run, props, kind, minConfidence, now)
	summary := FillSummary{RunID: run.RunID, Kind: kind, Executed: len(b.actions), BelowThreshold: len(b.records) - len(b.actions)}
	written, err := w.PutActions(ctx, b.actions)
	if err != nil {
		return summary, fmt.Errorf("execute fills of run %s: %w", run.RunID, err)
	}
	summary.NewItems = written
	if err := w.PutResults(ctx, b.results); err != nil {
		return summary, fmt.Errorf("execute fills of run %s: %w", run.RunID, err)
	}
	if err := w.PutActionRecords(ctx, b.records); err != nil {
		return summary, fmt.Errorf("execute fills of run %s: %w", run.RunID, err)
	}
	for start := 0; start < len(b.ids); start += EventBatchSize {
		ids := b.ids[start:min(start+EventBatchSize, len(b.ids))]
		for _, detail := range []string{eventActionExecuted, eventResultCaptured} {
			if err := w.EmitBatch(ctx, detail, kind, ids, run); err != nil {
				return summary, fmt.Errorf("execute fills of run %s: %w", run.RunID, err)
			}
		}
	}
	return summary, nil
}

func splitFills(run store.Run, props []chooser.Proposal, kind string, minConfidence float64, now time.Time) fillBatch {
	var b fillBatch
	ref := chooser.RunRef{RunID: run.RunID, ProgramID: run.ProgramID, Mode: chooser.ModeLive}
	at := chooser.FormatTimestamp(now)
	for i := range props {
		p := &props[i]
		if p.Kind != kind {
			continue
		}
		rec := chooser.BuildActionRecord(ref, *p, now)
		if p.Confidence == nil || *p.Confidence < minConfidence || p.Value == "" {
			rec.Status = StatusBelowThresh
			b.records = append(b.records, rec)
			continue
		}
		id := ActionID(run.RunID, p.GapID, p.Kind)
		rec.Status, rec.ActionID, rec.ExecutedAt = StatusExecuted, &id, &at
		b.records, b.ids = append(b.records, rec), append(b.ids, id)
		b.actions = append(b.actions, buildAction(run, *p, id, now))
		b.results = append(b.results, result.Row{
			ResultID: id, RunID: run.RunID, ActionID: id, Program: run.ProgramID, GapID: p.GapID, Subject: p.Subject,
			Field: p.Field, Kind: p.Kind, Value: p.Value, Source: p.Source, Confidence: p.Confidence, CapturedAt: at,
		})
	}
	return b
}

func buildAction(run store.Run, p chooser.Proposal, id string, now time.Time) store.Action {
	return store.Action{
		RunID: run.RunID, ActionID: id, ProgramID: run.ProgramID, ProgramVersion: run.ProgramVersion, GapID: p.GapID,
		Subject: p.Subject, Field: p.Field, Kind: p.Kind, Status: StatusExecuted, Value: p.Value, Source: p.Source,
		ApprovedBy: run.ApprovedBy, Confidence: *p.Confidence, ExecutedAt: now.UTC().Truncate(time.Second),
	}
}
