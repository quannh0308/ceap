package story

import (
	"context"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/ingest/personal"
)

type fakeRepo struct {
	latest    *dataset.Dataset
	getErr    error
	putErr    error
	written   []dataset.Dataset
	versions  map[int]dataset.Dataset
	schemas   []dataset.Schema
	schemaErr error
}

func (f *fakeRepo) GetDatasetVersion(_ context.Context, _ string, version int) (dataset.Dataset, error) {
	if f.getErr != nil {
		return dataset.Dataset{}, f.getErr
	}
	d, ok := f.versions[version]
	if !ok {
		return dataset.Dataset{}, dataset.ErrNotFound
	}
	return d, nil
}

func (f *fakeRepo) PutSchema(_ context.Context, _ string, _ int, s dataset.Schema) error {
	f.schemas = append(f.schemas, s)
	return f.schemaErr
}

func (f *fakeRepo) GetLatestDataset(context.Context, string) (dataset.Dataset, error) {
	if f.getErr != nil {
		return dataset.Dataset{}, f.getErr
	}
	if f.latest == nil {
		return dataset.Dataset{}, dataset.ErrNotFound
	}
	return *f.latest, nil
}

func (f *fakeRepo) PutDatasetVersion(_ context.Context, d dataset.Dataset) error {
	f.written = append(f.written, d)
	return f.putErr
}

func col(name, kind string, rows, nulls, distinct int64) dataset.ColumnProfile {
	return dataset.ColumnProfile{Name: name, Type: kind, RowCount: rows, NullCount: nulls, NonNullCount: rows - nulls, DistinctCount: distinct}
}

func retailProfile() []dataset.ColumnProfile {
	return []dataset.ColumnProfile{
		col("invoice", "string", 3000, 0, 439),
		col("stock_code", "string", 3000, 0, 400),
		col("description", "string", 3000, 60, 401),
		col("quantity", "bigint", 3000, 0, 7),
		col("invoice_date", "timestamp", 3000, 0, 439),
		col("price", "double", 3000, 0, 344),
		col("customer_id", "double", 3000, 578, 341),
		col("country", "string", 3000, 0, 6),
	}
}

type fakePersonal struct {
	found []personal.Finding
	err   error
}

func (f fakePersonal) ReadPersonal(context.Context, string, int) ([]personal.Finding, error) {
	return f.found, f.err
}

var phoneFinding = personal.Finding{Column: "phone__h", Kind: "phone", Reason: "99% of 2000 sampled values are phone numbers", Normaliser: "phone@1"}

func confirmedRetail() dataset.Schema {
	return dataset.Schema{
		Status: dataset.SchemaConfirmed, Source: dataset.SourceLLM, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
		PIIColumns: []string{"customer_id"}, Meanings: map[string]string{"price": "unit price"},
		ConfirmedBy: "user-1", ConfirmedAt: time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC),
	}
}
