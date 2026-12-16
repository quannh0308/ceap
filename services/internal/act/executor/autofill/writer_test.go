package autofill

import (
	"context"
	"testing"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeSender struct{ sent []any }

func (f *fakeSender) SendRecords(_ context.Context, items []any) error {
	f.sent = append(f.sent, items...)
	return nil
}

type fakeEvents struct {
	types   []string
	details []any
}

func (f *fakeEvents) Publish(_ context.Context, detailType string, detail any) error {
	f.types, f.details = append(f.types, detailType), append(f.details, detail)
	return nil
}

type countingPutter struct{ n int }

func (c *countingPutter) PutActions(_ context.Context, items []store.Action) (int, error) {
	c.n += len(items)
	return len(items), nil
}

func TestWriterSendsEachPartToItsSink(t *testing.T) {
	results, records, events, actions := &fakeSender{}, &fakeSender{}, &fakeEvents{}, &countingPutter{}
	w := NewWriter(actions, results, records, events)
	if n, err := w.PutActions(context.Background(), []store.Action{{ActionID: "a"}}); err != nil || n != 1 || actions.n != 1 {
		t.Fatalf("actions %d %v", n, err)
	}
	if err := w.PutResults(context.Background(), []result.Row{{ResultID: "a"}}); err != nil || len(results.sent) != 1 {
		t.Fatalf("results %v", err)
	}
	if err := w.PutActionRecords(context.Background(), []chooser.ActionRecord{{GapID: "g"}}); err != nil || len(records.sent) != 1 {
		t.Fatalf("records %v", err)
	}
	if err := w.EmitBatch(context.Background(), "ActionExecuted", Kind, []string{"a"}, liveRun); err != nil {
		t.Fatal(err)
	}
	got := events.details[0].(batchEvent)
	if events.types[0] != "ActionExecuted" || got.RunID != liveRun.RunID || got.Kind != Kind || got.ProgramVersion != 3 || len(got.ActionIDs) != 1 {
		t.Fatalf("event %+v", got)
	}
}
