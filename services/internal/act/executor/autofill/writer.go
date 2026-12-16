package autofill

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/result"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type ActionPutter interface {
	PutActions(ctx context.Context, items []store.Action) (int, error)
}

type RecordSender interface {
	SendRecords(ctx context.Context, items []any) error
}

type Publisher interface {
	Publish(ctx context.Context, detailType string, detail any) error
}

type Writer struct {
	ActionPutter
	results RecordSender
	records RecordSender
	events  Publisher
}

type batchEvent struct {
	RunID          string   `json:"runId"`
	ProgramID      string   `json:"programId"`
	ProgramVersion int      `json:"programVersion"`
	Mode           string   `json:"mode"`
	RunDay         string   `json:"runDay"`
	Kind           string   `json:"kind"`
	ActionIDs      []string `json:"actionIds"`
}

func NewWriter(actions ActionPutter, results, records RecordSender, events Publisher) *Writer {
	return &Writer{ActionPutter: actions, results: results, records: records, events: events}
}

func (w *Writer) PutResults(ctx context.Context, rows []result.Row) error {
	items := make([]any, len(rows))
	for i := range rows {
		items[i] = rows[i]
	}
	return w.results.SendRecords(ctx, items)
}

func (w *Writer) PutActionRecords(ctx context.Context, records []chooser.ActionRecord) error {
	items := make([]any, len(records))
	for i := range records {
		items[i] = records[i]
	}
	return w.records.SendRecords(ctx, items)
}

func (w *Writer) EmitBatch(ctx context.Context, detailType, kind string, ids []string, run store.Run) error {
	return w.events.Publish(ctx, detailType, batchEvent{
		RunID: run.RunID, ProgramID: run.ProgramID, ProgramVersion: run.ProgramVersion, Mode: run.Mode,
		RunDay: run.RunDay, Kind: kind, ActionIDs: ids,
	})
}
