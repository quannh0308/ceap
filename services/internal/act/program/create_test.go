package program

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
)

type memStore struct {
	versions []Version
	putErr   error
	getErr   error
}

func (m *memStore) PutProgramVersion(_ context.Context, v Version) error {
	if m.putErr != nil {
		return m.putErr
	}
	m.versions = append(m.versions, v)
	return nil
}

func (m *memStore) GetLatestProgram(context.Context, string) (Version, error) {
	if m.getErr != nil {
		return Version{}, m.getErr
	}
	if len(m.versions) == 0 {
		return Version{}, ErrProgramNotFound
	}
	return m.versions[len(m.versions)-1], nil
}

func (m *memStore) GetProgramVersion(_ context.Context, _ string, version int) (Version, error) {
	if version < 1 || version > len(m.versions) {
		return Version{}, ErrProgramNotFound
	}
	return m.versions[version-1], nil
}

var submitted = time.Date(2026, 12, 9, 10, 0, 0, 500, time.UTC)

func retailReader() DatasetReader {
	return DatasetReader{Repo: &fakeRepo{versions: []dataset.Dataset{confirmedRetail()}}, Profiles: &fakeProfiles{columns: retailColumns()}}
}

func submit(st Store, ds DatasetReader, spec, sql string) (Created, error) {
	return CreateProgram(context.Background(), st, ds, Submission{SpecYAML: spec, GapsSQL: sql, Actor: "user-sub", Now: submitted})
}

func TestCreateProgramStoresVersionsAndSkipsSameContent(t *testing.T) {
	st := &memStore{}
	first, err := submit(st, retailReader(), catalogFillYAML, validGapsSQL)
	if err != nil {
		t.Fatal(err)
	}
	want := Version{
		ID: "catalog-fill", Version: 1, Hash: HashBundle(Bundle{SpecYAML: catalogFillYAML, GapsSQL: validGapsSQL}),
		SpecYAML: catalogFillYAML, GapsSQL: validGapsSQL, DatasetID: "online_retail", CreatedBy: "user-sub",
		CreatedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
	}
	if diff := cmp.Diff(want, first.Version); diff != "" || !first.New || len(first.Warnings) != 0 {
		t.Fatalf("first = %+v, diff:\n%s", first, diff)
	}
	same, err := submit(st, retailReader(), catalogFillYAML, validGapsSQL)
	if err != nil || same.New || same.Version.Version != 1 || len(st.versions) != 1 {
		t.Fatalf("same = %+v, err %v, stored %d", same, err, len(st.versions))
	}
	next, err := submit(st, retailReader(), catalogFillYAML, validGapsSQL+" WHERE 1 = 1")
	if err != nil || !next.New || next.Version.Version != 2 {
		t.Fatalf("next = %+v, err %v", next, err)
	}
}

func TestCreateProgramStoresNothingWhenInvalid(t *testing.T) {
	tests := []struct {
		name, spec, sql string
		ds              DatasetReader
		want            []Problem
	}{
		{"malformed", "program: [x\n", validGapsSQL, retailReader(), []Problem{{"spec", "did not find expected ',' or ']' (line 2, column 1)"}}},
		{"rules", strings.Replace(catalogFillYAML, "holdout: 0.10", "holdout: 0.9", 1), "SELECT 1", retailReader(), []Problem{
			{"gaps", "must read the dataset through {{dataset}}"}, {"holdout", "must be between 0.01 and 0.5"},
		}},
		{"missing dataset", catalogFillYAML, validGapsSQL, DatasetReader{Repo: &fakeRepo{}}, []Problem{{"dataset", "dataset online_retail does not exist"}}},
		{"unknown subject", strings.Replace(catalogFillYAML, "subject: stock_code", "subject: sku", 1), validGapsSQL, retailReader(), []Problem{
			{"subject", "is not a column of dataset online_retail"},
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			st := &memStore{}
			_, err := submit(st, tt.ds, tt.spec, tt.sql)
			var pe *ProblemsError
			if !errors.As(err, &pe) || !errors.Is(err, ErrInvalidProgram) {
				t.Fatalf("err = %v", err)
			}
			if diff := cmp.Diff(tt.want, pe.Problems); diff != "" || len(st.versions) > 0 {
				t.Fatalf("problems mismatch (-want +got):\n%s, stored %d", diff, len(st.versions))
			}
		})
	}
}

func TestCreateProgramErrors(t *testing.T) {
	unconfirmed := DatasetReader{Repo: &fakeRepo{versions: []dataset.Dataset{{}}}}
	tests := []struct {
		name string
		st   *memStore
		ds   DatasetReader
		sub  Submission
		want error
	}{
		{"no actor", &memStore{}, retailReader(), Submission{SpecYAML: catalogFillYAML}, dataset.ErrNoActor},
		{"too large", &memStore{}, retailReader(), Submission{SpecYAML: strings.Repeat("a", MaxSpecBytes+1), Actor: "u"}, ErrTooLarge},
		{"not confirmed", &memStore{}, unconfirmed, Submission{SpecYAML: catalogFillYAML, GapsSQL: validGapsSQL, Actor: "u"}, ErrSchemaNotConfirmed},
		{"store down", &memStore{getErr: errBoom}, retailReader(), Submission{SpecYAML: catalogFillYAML, GapsSQL: validGapsSQL, Actor: "u"}, errBoom},
		{"conflict", &memStore{putErr: ErrVersionConflict}, retailReader(), Submission{SpecYAML: catalogFillYAML, GapsSQL: validGapsSQL, Actor: "u"}, ErrVersionConflict},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := CreateProgram(context.Background(), tt.st, tt.ds, tt.sub); !errors.Is(err, tt.want) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if len(tt.st.versions) > 0 {
				t.Fatal("a version was stored")
			}
		})
	}
}

func TestProblemsErrorCountsProblems(t *testing.T) {
	if got := (&ProblemsError{Problems: make([]Problem, 1)}).Error(); got != "1 problem" {
		t.Fatal(got)
	}
	if got := (&ProblemsError{Problems: make([]Problem, 2)}).Error(); got != "2 problems" {
		t.Fatal(got)
	}
}
