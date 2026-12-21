package api

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

func TestTheSweepDropsPersonalTagsOnACategoryOnce(t *testing.T) {
	d := proposedRetail()
	d.Schema.Status, d.Schema.ConfirmedBy = dataset.SchemaConfirmed, dataset.ReadByCEAP
	d.Schema.PIIColumns = []string{"customer_id", "country"}
	cols := []dataset.ColumnProfile{
		{Name: "customer_id", Type: "string", RowCount: 3000, NonNullCount: 3000, DistinctCount: 400},
		{Name: "country", Type: "string", RowCount: 3000, NonNullCount: 3000, DistinctCount: 8},
	}
	repo := &fakeDatasets{latest: d}
	s := &Server{deps: Deps{Datasets: repo, Profiles: fakeProfiles{columns: cols}, Now: func() time.Time { return fixedNow }}}
	s.deps.Home.Blobs = &memBlobs{items: map[string][]byte{}}
	m := memberVersion{"online_retail", 1}
	if err := s.revisePersonalOf(context.Background(), m); err != nil {
		t.Fatal(err)
	}
	if len(repo.schemas) != 1 || !slices.Equal(repo.schemas[0].PIIColumns, []string{"customer_id"}) || repo.schemas[0].ConfirmedBy != dataset.ReadByCEAP {
		t.Fatalf("schemas %+v", repo.schemas)
	}
	if err := s.revisePersonalOf(context.Background(), m); err != nil || len(repo.schemas) != 1 {
		t.Fatalf("revised twice: %v %d", err, len(repo.schemas))
	}
}
