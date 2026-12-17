package api

import (
	"testing"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

func TestAnAppendDatasetShowsItsKindAndRuns(t *testing.T) {
	got := convertDataset(dataset.Dataset{ID: "hdfs_logs", Version: 1, Kind: dataset.KindAppend, Runs: 9})
	if got.Kind == nil || *got.Kind != gen.Append || got.Runs == nil || *got.Runs != 9 {
		t.Fatalf("got kind %v runs %v", got.Kind, got.Runs)
	}
	plain := convertDataset(dataset.Dataset{ID: "orders", Version: 3})
	if plain.Kind != nil || plain.Runs != nil {
		t.Fatalf("a snapshot dataset shows kind %v runs %v", plain.Kind, plain.Runs)
	}
}
