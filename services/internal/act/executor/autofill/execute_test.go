package autofill

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var (
	executedAt = time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
	liveRun    = store.Run{
		RunID: testRun.RunID, ProgramID: "catalog-fill", Mode: store.ModeLive, Status: store.StatusRunning,
		RunDay: "2026-12-09", ProgramVersion: 3, ApprovedBy: "user-sub",
	}
	errBoom = errors.New("boom")
)

type fakeFillWriter struct {
	stored  map[string]store.Action
	results []result.Row
	records []chooser.ActionRecord
	events  map[string][][]string
	failAt  string
}

func newFakeFillWriter() *fakeFillWriter {
	return &fakeFillWriter{stored: map[string]store.Action{}, events: map[string][][]string{}}
}

func (f *fakeFillWriter) fail(step string) error {
	if f.failAt == step {
		return fmt.Errorf("%s: %w", step, errBoom)
	}
	return nil
}

func (f *fakeFillWriter) PutActions(_ context.Context, items []store.Action) (int, error) {
	n := 0
	for i := range items {
		if _, ok := f.stored[items[i].ActionID]; !ok {
			f.stored[items[i].ActionID], n = items[i], n+1
		}
	}
	return n, f.fail("actions")
}

func (f *fakeFillWriter) PutResults(_ context.Context, rows []result.Row) error {
	f.results = append(f.results, rows...)
	return f.fail("results")
}

func (f *fakeFillWriter) PutActionRecords(_ context.Context, records []chooser.ActionRecord) error {
	f.records = append(f.records, records...)
	return f.fail("records")
}

func (f *fakeFillWriter) EmitBatch(_ context.Context, detailType, _ string, ids []string, _ store.Run) error {
	f.events[detailType] = append(f.events[detailType], ids)
	return f.fail(detailType)
}

func fill(gap string, confidence float64) chooser.Proposal {
	return chooser.Proposal{GapID: gap, Subject: "s" + gap, Field: "description", Kind: Kind, Value: "BOX", Source: "lookup_same_key:12 rows", Confidence: &confidence}
}

func TestExecuteFillsWritesOnlyFillsAtTheThreshold(t *testing.T) {
	w := newFakeFillWriter()
	props := []chooser.Proposal{fill("g1", 0.9231), fill("g2", 0.85), {GapID: "g3", Kind: "ask"}, {GapID: "g4", Kind: Kind}}
	got, err := ExecuteFills(context.Background(), liveRun, props, Kind, 0.9, w, executedAt)
	if err != nil {
		t.Fatal(err)
	}
	if got != (FillSummary{RunID: liveRun.RunID, Kind: Kind, Executed: 1, BelowThreshold: 2, NewItems: 1}) {
		t.Fatalf("summary = %+v", got)
	}
	id := ActionID(liveRun.RunID, "g1", Kind)
	a := w.stored[id]
	if a.Status != StatusExecuted || a.Value != "BOX" || a.ApprovedBy != "user-sub" || a.Confidence != 0.9231 || a.Source != "lookup_same_key:12 rows" {
		t.Fatalf("action = %+v", a)
	}
	if len(w.results) != 1 || w.results[0].ResultID != id || w.results[0].CapturedAt != "2026-12-09T11:00:00.000Z" {
		t.Fatalf("results = %+v", w.results)
	}
	statuses := map[string]string{}
	for _, r := range w.records {
		statuses[r.GapID] = r.Status
		if r.DryRun {
			t.Fatalf("a live record is marked dry run: %+v", r)
		}
	}
	if fmt.Sprint(statuses) != "map[g1:executed g2:below_threshold g4:below_threshold]" {
		t.Fatalf("statuses = %v", statuses)
	}
	if len(w.events[eventActionExecuted]) != 1 || len(w.events[eventResultCaptured]) != 1 {
		t.Fatalf("events = %v", w.events)
	}
}

func TestExecuteFillsRetryWritesNothingTwice(t *testing.T) {
	w := newFakeFillWriter()
	props := []chooser.Proposal{fill("g1", 0.95), fill("g2", 0.95)}
	w.failAt = "results"
	if _, err := ExecuteFills(context.Background(), liveRun, props, Kind, 0.9, w, executedAt); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	w.failAt = ""
	got, err := ExecuteFills(context.Background(), liveRun, props, Kind, 0.9, w, executedAt.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if got.NewItems != 0 || got.Executed != 2 || len(w.stored) != 2 {
		t.Fatalf("summary %+v, stored %d", got, len(w.stored))
	}
}

func TestExecuteFillsEmitsBatchesOfAHundred(t *testing.T) {
	w := newFakeFillWriter()
	var props []chooser.Proposal
	for i := range 250 {
		props = append(props, fill(fmt.Sprint(i), 0.95))
	}
	if _, err := ExecuteFills(context.Background(), liveRun, props, Kind, 0.9, w, executedAt); err != nil {
		t.Fatal(err)
	}
	sizes := []int{}
	for _, ids := range w.events[eventActionExecuted] {
		sizes = append(sizes, len(ids))
	}
	if fmt.Sprint(sizes) != "[100 100 50]" || len(w.events[eventResultCaptured]) != 3 {
		t.Fatalf("batches = %v", sizes)
	}
}

func TestExecuteFillsStopsOnEveryWriteFailure(t *testing.T) {
	for _, step := range []string{"actions", "results", "records", eventActionExecuted, eventResultCaptured} {
		w := newFakeFillWriter()
		w.failAt = step
		if _, err := ExecuteFills(context.Background(), liveRun, []chooser.Proposal{fill("g1", 0.95)}, Kind, 0.9, w, executedAt); !errors.Is(err, errBoom) {
			t.Errorf("%s: err = %v", step, err)
		}
	}
}

func TestActionIDIsStableAndShort(t *testing.T) {
	a, b := ActionID("r", "g", Kind), ActionID("r", "g", Kind)
	if a != b || len(a) != 26 || a == ActionID("r", "g", "ask") {
		t.Fatalf("ids %s %s", a, b)
	}
}

func TestPropertyAFillBelowTheThresholdIsNeverWritten(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		threshold := rapid.Float64Range(0, 1).Draw(t, "threshold")
		var props []chooser.Proposal
		for i := range rapid.IntRange(0, 40).Draw(t, "fills") {
			top := rapid.IntRange(0, 30).Draw(t, "top")
			c := Candidate{TopCount: top, Total: top + rapid.IntRange(0, 30).Draw(t, "rest"), TopValue: "V"}
			est := buildEstimate(c, rapid.Float64Range(0, 1).Draw(t, "estimate threshold"))
			props = append(props, chooser.Proposal{GapID: fmt.Sprint(i), Kind: Kind, Value: est.Value, Confidence: &est.Confidence})
		}
		w := newFakeFillWriter()
		if _, err := ExecuteFills(context.Background(), liveRun, props, Kind, threshold, w, executedAt); err != nil {
			t.Fatal(err)
		}
		for _, a := range w.stored {
			if a.Confidence < threshold {
				t.Fatalf("action %s has confidence %v below %v", a.ActionID, a.Confidence, threshold)
			}
		}
		for _, r := range w.results {
			if r.Confidence == nil || *r.Confidence < threshold {
				t.Fatalf("result %s has confidence %v below %v", r.ResultID, r.Confidence, threshold)
			}
		}
	})
}
