package dataset

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
)

type fakeRepo struct {
	latest    *Dataset
	getErr    error
	putErr    error
	written   []Dataset
	versions  map[int]Dataset
	schemas   []Schema
	schemaErr error
}

func (f *fakeRepo) GetDatasetVersion(_ context.Context, _ string, version int) (Dataset, error) {
	if f.getErr != nil {
		return Dataset{}, f.getErr
	}
	d, ok := f.versions[version]
	if !ok {
		return Dataset{}, ErrNotFound
	}
	return d, nil
}

func (f *fakeRepo) PutSchema(_ context.Context, _ string, _ int, s Schema) error {
	f.schemas = append(f.schemas, s)
	return f.schemaErr
}

func (f *fakeRepo) GetLatestDataset(context.Context, string) (Dataset, error) {
	if f.getErr != nil {
		return Dataset{}, f.getErr
	}
	if f.latest == nil {
		return Dataset{}, ErrNotFound
	}
	return *f.latest, nil
}

func (f *fakeRepo) PutDatasetVersion(_ context.Context, d Dataset) error {
	f.written = append(f.written, d)
	return f.putErr
}

type fakePresigner struct {
	key      string
	maxBytes int64
	ttl      time.Duration
	err      error
}

func (f *fakePresigner) PresignUpload(_ context.Context, key string, maxBytes int64, ttl time.Duration) (Upload, error) {
	f.key, f.maxBytes, f.ttl = key, maxBytes, ttl
	return Upload{URL: "https://landing", Fields: map[string]string{"key": key}}, f.err
}

type fakeReader struct {
	columns []ColumnProfile
	err     error
	version int
}

func (f *fakeReader) ReadProfile(_ context.Context, _ string, version int) ([]ColumnProfile, error) {
	f.version = version
	return f.columns, f.err
}

var now = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

func TestValidateDatasetID(t *testing.T) {
	tests := []struct {
		id    string
		valid bool
	}{
		{"online_retail", true},
		{"ab", true},
		{"a", false},
		{"Online", false},
		{"1retail", false},
		{"retail-2", false},
		{"a" + strings.Repeat("b", 39), true},
		{"a" + strings.Repeat("b", 40), false},
	}
	for _, tt := range tests {
		t.Run(tt.id, func(t *testing.T) {
			err := ValidateDatasetID(tt.id)
			if (err == nil) != tt.valid {
				t.Fatalf("ValidateDatasetID(%q) = %v, want valid %v", tt.id, err, tt.valid)
			}
			if err != nil && !errors.Is(err, ErrInvalid) {
				t.Fatalf("error %v does not wrap ErrInvalid", err)
			}
		})
	}
}

func TestValidateRegistrationNamesTheField(t *testing.T) {
	tests := []struct {
		name  string
		req   Registration
		field string
	}{
		{"bad id", Registration{ID: "A", Format: FormatCSV, FileName: "a.csv"}, "id"},
		{"bad format", Registration{ID: "ok_id", Format: "xlsx", FileName: "a.csv"}, "format"},
		{"path in file name", Registration{ID: "ok_id", Format: FormatCSV, FileName: "../a.csv"}, "fileName"},
		{"empty file name", Registration{ID: "ok_id", Format: FormatParquet}, "fileName"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var fe *FieldError
			if err := ValidateRegistration(tt.req); !errors.As(err, &fe) || fe.Field != tt.field {
				t.Fatalf("ValidateRegistration = %v, want field %s", err, tt.field)
			}
		})
	}
}

func TestRegisterDatasetVersions(t *testing.T) {
	tests := []struct {
		name    string
		latest  *Dataset
		version int
	}{
		{"first version", nil, 1},
		{"next after ready", &Dataset{Version: 4, Status: StatusReady}, 5},
		{"next after failed", &Dataset{Version: 2, Status: StatusFailed}, 3},
		{"next after pending", &Dataset{Version: 1, Status: StatusPendingUpload}, 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, presigner := &fakeRepo{latest: tt.latest}, &fakePresigner{}
			req := Registration{ID: "online_retail", Format: FormatCSV, FileName: "online_retail.csv"}
			d, upload, err := RegisterDataset(context.Background(), repo, presigner, req, now)
			if err != nil {
				t.Fatal(err)
			}
			want := Dataset{
				ID: "online_retail", Version: tt.version, Format: FormatCSV, FileName: "online_retail.csv",
				Status: StatusPendingUpload, Table: "ceap.ds_online_retail", CreatedAt: now, UpdatedAt: now,
			}
			if diff := cmp.Diff([]Dataset{want}, repo.written); diff != "" {
				t.Fatalf("written mismatch (-want +got):\n%s", diff)
			}
			if !cmp.Equal(d, want) || !upload.ExpiresAt.Equal(now.Add(15*time.Minute)) {
				t.Fatalf("got %+v, %+v", d, upload)
			}
		})
	}
}

func TestRegisterDatasetLimitsTheUpload(t *testing.T) {
	presigner := &fakePresigner{}
	req := Registration{ID: "online_retail", Format: FormatCSV, FileName: "online_retail.csv"}
	if _, _, err := RegisterDataset(context.Background(), &fakeRepo{}, presigner, req, now); err != nil {
		t.Fatal(err)
	}
	if presigner.key != "uploads/online_retail/1/online_retail.csv" || presigner.maxBytes != 1<<30 || presigner.ttl != 15*time.Minute {
		t.Fatalf("presign = %q %d %s", presigner.key, presigner.maxBytes, presigner.ttl)
	}
}

func TestRegisterDatasetErrors(t *testing.T) {
	boom := errors.New("boom")
	tests := []struct {
		name      string
		repo      *fakeRepo
		presigner *fakePresigner
		want      error
		writes    int
	}{
		{"ingesting", &fakeRepo{latest: &Dataset{Version: 1, Status: StatusIngesting}}, &fakePresigner{}, ErrBusy, 0},
		{"profiling", &fakeRepo{latest: &Dataset{Version: 1, Status: StatusProfiling}}, &fakePresigner{}, ErrBusy, 0},
		{"conditional write lost", &fakeRepo{putErr: ErrVersionTaken}, &fakePresigner{}, ErrVersionTaken, 1},
		{"read fails", &fakeRepo{getErr: boom}, &fakePresigner{}, boom, 0},
		{"presign fails", &fakeRepo{}, &fakePresigner{err: boom}, boom, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := Registration{ID: "online_retail", Format: FormatCSV, FileName: "a.csv"}
			_, _, err := RegisterDataset(context.Background(), tt.repo, tt.presigner, req, now)
			if !errors.Is(err, tt.want) || len(tt.repo.written) != tt.writes {
				t.Fatalf("err = %v, writes = %d", err, len(tt.repo.written))
			}
		})
	}
}

func TestRegisterDatasetRejectsBadInput(t *testing.T) {
	repo := &fakeRepo{}
	req := Registration{ID: "Bad", Format: FormatCSV, FileName: "a.csv"}
	if _, _, err := RegisterDataset(context.Background(), repo, &fakePresigner{}, req, now); !errors.Is(err, ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestReadDatasetProfile(t *testing.T) {
	columns := []ColumnProfile{{Name: "description", Type: "string", RowCount: 3000}}
	boom := errors.New("boom")
	tests := []struct {
		name    string
		id      string
		repo    *fakeRepo
		reader  *fakeReader
		want    error
		columns []ColumnProfile
	}{
		{"ready", "retail", &fakeRepo{latest: &Dataset{Version: 2, Status: StatusReady}}, &fakeReader{columns: columns}, nil, columns},
		{"not ready", "retail", &fakeRepo{latest: &Dataset{Version: 2, Status: StatusProfiling}}, &fakeReader{}, ErrNotReady, nil},
		{"missing", "retail", &fakeRepo{}, &fakeReader{}, ErrNotFound, nil},
		{"bad id", "R", &fakeRepo{}, &fakeReader{}, ErrInvalid, nil},
		{"query fails", "retail", &fakeRepo{latest: &Dataset{Version: 2, Status: StatusReady}}, &fakeReader{err: boom}, boom, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, got, err := ReadDatasetProfile(context.Background(), tt.repo, tt.reader, tt.id)
			if !errors.Is(err, tt.want) || (tt.want == nil && err != nil) {
				t.Fatalf("err = %v, want %v", err, tt.want)
			}
			if diff := cmp.Diff(tt.columns, got); diff != "" {
				t.Fatalf("columns mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestReadDatasetProfileReadsTheLatestVersion(t *testing.T) {
	reader := &fakeReader{}
	repo := &fakeRepo{latest: &Dataset{Version: 7, Status: StatusReady}}
	if _, _, err := ReadDatasetProfile(context.Background(), repo, reader, "retail"); err != nil {
		t.Fatal(err)
	}
	if reader.version != 7 {
		t.Fatalf("version = %d, want 7", reader.version)
	}
}

func TestStatusErrorNamesTheStatus(t *testing.T) {
	repo := &fakeRepo{latest: &Dataset{Version: 3, Status: StatusIngesting}}
	_, _, err := ReadDatasetProfile(context.Background(), repo, &fakeReader{}, "retail")
	var se *StatusError
	if !errors.As(err, &se) || se.Status != StatusIngesting || err.Error() != "dataset retail version 3 is INGESTING: dataset version is not ready" {
		t.Fatalf("err = %v", err)
	}
}
