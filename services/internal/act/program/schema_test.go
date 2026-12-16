package program

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

var errBoom = errors.New("boom")

type fakeRepo struct {
	versions []dataset.Dataset
	err      error
	reads    []int
}

func (f *fakeRepo) GetLatestDataset(ctx context.Context, id string) (dataset.Dataset, error) {
	if f.err != nil {
		return dataset.Dataset{}, f.err
	}
	if len(f.versions) == 0 {
		return dataset.Dataset{}, fmt.Errorf("dataset %s: %w", id, dataset.ErrNotFound)
	}
	return f.GetDatasetVersion(ctx, id, len(f.versions))
}

func (f *fakeRepo) GetDatasetVersion(_ context.Context, _ string, version int) (dataset.Dataset, error) {
	f.reads = append(f.reads, version)
	d := f.versions[version-1]
	d.Version = version
	return d, nil
}

func (f *fakeRepo) PutDatasetVersion(context.Context, dataset.Dataset) error { return nil }

func (f *fakeRepo) PutSchema(context.Context, string, int, dataset.Schema) error { return nil }

type fakeProfiles struct {
	columns []dataset.ColumnProfile
	err     error
	version int
}

func (f *fakeProfiles) ReadProfile(_ context.Context, _ string, version int) ([]dataset.ColumnProfile, error) {
	f.version = version
	return f.columns, f.err
}

func retailColumns() []dataset.ColumnProfile {
	top := []dataset.TopValue{{Value: "13085.0", Count: 4}}
	return []dataset.ColumnProfile{
		{Name: "stock_code", Type: "string"}, {Name: "description", Type: "string"},
		{Name: "invoice_date", Type: "timestamp"}, {Name: "customer_id", Type: "string", TopValues: top},
	}
}

func confirmedRetail() dataset.Dataset {
	return dataset.Dataset{ID: "online_retail", Status: dataset.StatusReady, Schema: dataset.Schema{
		Status: dataset.SchemaConfirmed, EntityKey: []string{"stock_code"}, TimeColumn: "invoice_date",
		PIIColumns: []string{"customer_id"},
	}}
}

func TestReadConfirmedDatasetWalksBackToTheConfirmedVersion(t *testing.T) {
	repo := &fakeRepo{versions: []dataset.Dataset{confirmedRetail(), {Status: dataset.StatusReady}, {Status: dataset.StatusIngesting}}}
	profiles := &fakeProfiles{columns: retailColumns()}
	got, err := ReadConfirmedDataset(context.Background(), DatasetReader{Repo: repo, Profiles: profiles}, "online_retail")
	if err != nil {
		t.Fatal(err)
	}
	if got.Dataset.Version != 1 || profiles.version != 1 || !cmp.Equal(repo.reads, []int{3, 2, 1}) {
		t.Fatalf("version %d, profile version %d, reads %v", got.Dataset.Version, profiles.version, repo.reads)
	}
	if c := got.Columns[3]; !c.Masked || c.TopValues != nil {
		t.Fatalf("customer_id profile not masked: %+v", c)
	}
}

func TestReadConfirmedDatasetErrors(t *testing.T) {
	tests := []struct {
		name     string
		repo     *fakeRepo
		profiles *fakeProfiles
		want     error
	}{
		{"missing", &fakeRepo{}, &fakeProfiles{}, dataset.ErrNotFound},
		{"never confirmed", &fakeRepo{versions: []dataset.Dataset{{}, {}}}, &fakeProfiles{}, ErrSchemaNotConfirmed},
		{"store down", &fakeRepo{err: errBoom}, &fakeProfiles{}, errBoom},
		{"profile down", &fakeRepo{versions: []dataset.Dataset{confirmedRetail()}}, &fakeProfiles{err: errBoom}, errBoom},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := ReadConfirmedDataset(context.Background(), DatasetReader{Repo: tt.repo, Profiles: tt.profiles}, "online_retail")
			if !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestValidateAgainstSchema(t *testing.T) {
	b := validBundle(t)
	schema := confirmedRetail().Schema
	if problems := ValidateAgainstSchema(b, schema, retailColumns()); len(problems) > 0 {
		t.Fatalf("problems = %v", problems)
	}
	b.Spec.Subject = "stockcode"
	schema.Status = dataset.SchemaProposed
	want := []Problem{{"dataset", "has no confirmed schema"}, {"subject", "is not a column of dataset online_retail"}}
	if diff := cmp.Diff(want, ValidateAgainstSchema(b, schema, retailColumns())); diff != "" {
		t.Fatalf("problems mismatch (-want +got):\n%s", diff)
	}
}

func TestCheckDataset(t *testing.T) {
	ds := DatasetReader{Repo: &fakeRepo{versions: []dataset.Dataset{confirmedRetail()}}, Profiles: &fakeProfiles{columns: retailColumns()}}
	b := validBundle(t)
	if _, problems, err := checkDataset(context.Background(), ds, b); err != nil || len(problems) > 0 {
		t.Fatalf("problems %v, err %v", problems, err)
	}
	b.Spec.Dataset = "other"
	_, problems, err := checkDataset(context.Background(), DatasetReader{Repo: &fakeRepo{}}, b)
	if err != nil || !cmp.Equal(problems, []Problem{{"dataset", "dataset other does not exist"}}) {
		t.Fatalf("problems %v, err %v", problems, err)
	}
	b.Spec.Dataset = "Bad"
	if _, problems, err := checkDataset(context.Background(), DatasetReader{}, b); err != nil || problems != nil {
		t.Fatalf("problems %v, err %v", problems, err)
	}
	if _, _, err := checkDataset(context.Background(), DatasetReader{Repo: &fakeRepo{err: errBoom}}, validBundle(t)); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}
