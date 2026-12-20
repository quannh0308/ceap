package main

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/llm"
	"github.com/quannh0308/ceap/services/internal/understand/story"
)

type fakeRepo struct{ status dataset.Status }

func (f fakeRepo) GetLatestDataset(context.Context, string) (dataset.Dataset, error) {
	return dataset.Dataset{}, dataset.ErrNotFound
}

func (f fakeRepo) PutDatasetVersion(context.Context, dataset.Dataset) error { return nil }

func (f fakeRepo) GetDatasetVersion(_ context.Context, id string, version int) (dataset.Dataset, error) {
	if version != 1 {
		return dataset.Dataset{}, dataset.ErrNotFound
	}
	return dataset.Dataset{ID: id, Version: version, Status: f.status}, nil
}

func (f fakeRepo) PutSchema(context.Context, string, int, dataset.Schema) error { return nil }

type fakeProfiles struct{}

func (fakeProfiles) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	return []dataset.ColumnProfile{{Name: "stock_code", Type: "string", RowCount: 10, DistinctCount: 5}}, nil
}

type fakeSampler struct{}

func (fakeSampler) SampleRows(context.Context, dataset.Dataset, int) (dataset.Sample, error) {
	return dataset.Sample{}, nil
}

type fakeLabeler struct{}

func (fakeLabeler) LabelSchema(context.Context, llm.Prompt) (llm.SchemaLabels, error) {
	return llm.SchemaLabels{EntityKey: []string{"stock_code"}}, nil
}

func newDeps(status dataset.Status) story.ProposeDeps {
	return story.ProposeDeps{
		Repo: fakeRepo{status: status}, Profiles: fakeProfiles{}, Sampler: fakeSampler{}, Labeler: fakeLabeler{},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
}

func TestHandlerProposesTheSchemaAndAcceptsAConfidentReading(t *testing.T) {
	got, err := newHandler(newDeps(dataset.StatusReady))(context.Background(), event{DatasetID: "online_retail", Version: 1})
	if err != nil || got != (result{SchemaStatus: "CONFIRMED", Source: "llm"}) {
		t.Fatalf("result = %+v, err = %v", got, err)
	}
}

func TestHandlerReturnsTheProposalError(t *testing.T) {
	_, err := newHandler(newDeps(dataset.StatusProfiling))(context.Background(), event{DatasetID: "online_retail", Version: 1})
	if !errors.Is(err, dataset.ErrNotReady) {
		t.Fatalf("err = %v", err)
	}
}
