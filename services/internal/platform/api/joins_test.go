package api

import (
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func TestConvertReadsListsEveryDataset(t *testing.T) {
	if convertReads(nil) != nil {
		t.Fatal("no reads, no list")
	}
	got := convertReads([]store.DatasetRead{{Name: "dataset", DatasetID: "orders", Version: 2}, {Name: "people", DatasetID: "customers", Version: 1}})
	want := []gen.DatasetRead{{Name: "dataset", Dataset: "orders", Version: 2}, {Name: "people", Dataset: "customers", Version: 1}}
	if diff := cmp.Diff(want, *got); diff != "" {
		t.Fatal(diff)
	}
}
