package main

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/autofill"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var errBoom = errors.New("boom")

type onceWriter struct{ stored map[string]int }

func (o *onceWriter) PutActions(_ context.Context, items []store.Action) (int, error) {
	n := 0
	for i := range items {
		if o.stored[items[i].ActionID] == 0 {
			n++
		}
		o.stored[items[i].ActionID]++
	}
	return n, nil
}

func (o *onceWriter) PutResults(context.Context, []result.Row) error { return nil }

func (o *onceWriter) PutActionRecords(context.Context, []chooser.ActionRecord) error { return nil }

func (o *onceWriter) EmitBatch(context.Context, string, string, []string, store.Run) error {
	return nil
}

type batchActions struct {
	seen []string
}

func (b *batchActions) ListRunActions(ctx context.Context, _ string) ([]store.Action, error) {
	ids, _ := store.ActionIDsFrom(ctx)
	b.seen = append(b.seen, ids...)
	return nil, nil
}

func (b *batchActions) MoveAction(context.Context, *store.Action, string) (bool, error) {
	return false, nil
}

func TestExecuteAnAskBatchListsOnlyItsActions(t *testing.T) {
	deps, _ := buildDeps(t, nil)
	actions := &batchActions{}
	deps.executors, deps.ask = fakeExecutors{}, ask.Deps{Actions: actions}
	deps.files = fakeFiles{ids: map[string][]string{"b1": {"a1", "a2"}}}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask", Batch: "b1"}); err != nil {
		t.Fatal(err)
	}
	if len(actions.seen) != 2 || actions.seen[1] != "a2" {
		t.Fatalf("listed %v", actions.seen)
	}
	deps.files = fakeFiles{err: errBoom}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask", Batch: "b1"}); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func buildFillBatches(rt *rapid.T) (files fakeFiles, total int) {
	total = rapid.IntRange(1, 300).Draw(rt, "fills")
	size := rapid.IntRange(1, 60).Draw(rt, "size")
	props := make([]chooser.Proposal, total)
	for i := range props {
		props[i] = chooser.Proposal{GapID: fmt.Sprintf("g%d", i), Kind: autofill.Kind, Value: "BOX", Confidence: confidence(0.99)}
	}
	files = fakeFiles{batches: map[string][]chooser.Proposal{}}
	for n, span := range chooser.SplitBatches(total, size) {
		files.batches[fmt.Sprint(n)] = props[span[0]:span[1]]
	}
	return files, total
}

func TestRetriedFillBatchesStoreEachActionOnce(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		files, total := buildFillBatches(rt)
		deps, _ := buildDeps(t, nil)
		w := &onceWriter{stored: map[string]int{}}
		deps.files, deps.writer = files, w
		fresh := 0
		for key := range files.batches {
			for range rapid.IntRange(1, 4).Draw(rt, "tries") {
				got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: autofill.Kind, Batch: key})
				if err != nil {
					rt.Fatal(err)
				}
				fresh += got.(autofill.FillSummary).NewItems
			}
		}
		if fresh != total || len(w.stored) != total {
			rt.Fatalf("%d new actions over %d distinct, want %d", fresh, len(w.stored), total)
		}
	})
}
