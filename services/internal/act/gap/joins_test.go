package gap

import (
	"context"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type versionsByID map[string][]dataset.Dataset

func (v versionsByID) ListDatasetVersions(_ context.Context, id string) ([]dataset.Dataset, error) {
	return v[id], nil
}

func readyAt(version int, day string) dataset.Dataset {
	at, _ := timeParse(day)
	return dataset.Dataset{Version: version, Status: dataset.StatusReady, Schema: dataset.Schema{Status: dataset.SchemaConfirmed}, CreatedAt: at}
}

func TestPickReadsRecordsEveryDatasetVersion(t *testing.T) {
	v := program.Version{ID: "combo", DatasetID: "orders", SpecYAML: "program: combo\ndataset: orders\njoins:\n  people: customers\n  notes: reviews\n"}
	versions := versionsByID{
		"customers": {readyAt(3, "2026-12-10"), readyAt(2, "2026-12-01")},
		"reviews":   {readyAt(1, "2026-12-01")},
	}
	got, err := pickReads(context.Background(), versions, v, 5, "2026-12-09")
	if err != nil {
		t.Fatal(err)
	}
	want := []store.DatasetRead{{Name: "dataset", DatasetID: "orders", Version: 5}, {Name: "notes", DatasetID: "reviews", Version: 1}, {Name: "people", DatasetID: "customers", Version: 2}}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatal(diff)
	}
	if diff := cmp.Diff(want[1:], joinReads(got)); diff != "" {
		t.Fatal(diff)
	}
}

func TestPickReadsFailsWhenAJoinHasNoReadyVersion(t *testing.T) {
	v := program.Version{ID: "combo", DatasetID: "orders", SpecYAML: "program: combo\ndataset: orders\njoins:\n  people: customers\n"}
	if _, err := pickReads(context.Background(), versionsByID{}, v, 1, "2026-12-09"); err == nil {
		t.Fatal("want an error")
	}
}

func TestPickReadsKeepsTheBaseForAnUnreadableSpec(t *testing.T) {
	v := program.Version{ID: "combo", DatasetID: "orders", SpecYAML: ": : :"}
	got, err := pickReads(context.Background(), versionsByID{}, v, 1, "2026-12-09")
	if err != nil || len(got) != 1 || len(joinReads(got)) != 0 {
		t.Fatalf("got %v, %v", got, err)
	}
}

func timeParse(day string) (t time.Time, err error) { return time.Parse(dayLayout, day) }
