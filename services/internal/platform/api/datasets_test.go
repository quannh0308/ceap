package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type fakeDatasets struct {
	latest    *dataset.Dataset
	err       error
	put       error
	schemas   []dataset.Schema
	schemaErr error
}

func (f *fakeDatasets) GetLatestDataset(context.Context, string) (dataset.Dataset, error) {
	if f.err != nil {
		return dataset.Dataset{}, f.err
	}
	if f.latest == nil {
		return dataset.Dataset{}, dataset.ErrNotFound
	}
	return *f.latest, nil
}

func (f *fakeDatasets) PutDatasetVersion(context.Context, dataset.Dataset) error { return f.put }

func (f *fakeDatasets) GetDatasetVersion(ctx context.Context, id string, _ int) (dataset.Dataset, error) {
	return f.GetLatestDataset(ctx, id)
}

func (f *fakeDatasets) PutSchema(_ context.Context, _ string, _ int, s dataset.Schema) error {
	f.schemas = append(f.schemas, s)
	return f.schemaErr
}

type fakePresigner struct{}

func (fakePresigner) PresignUpload(_ context.Context, key string, _ int64, _ time.Duration) (dataset.Upload, error) {
	return dataset.Upload{URL: "https://landing", Fields: map[string]string{"key": key}}, nil
}

type fakeProfiles struct {
	columns []dataset.ColumnProfile
	err     error
}

func (f fakeProfiles) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	return f.columns, f.err
}

var fixedNow = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)

func noneSchema() map[string]any {
	return map[string]any{
		"status": "NONE", "source": nil, "entityKey": []any{}, "timeColumn": nil, "piiColumns": []any{},
		"meanings": map[string]any{}, "reasons": []any{}, "summary": nil, "suggestedKey": []any{}, "confirmedBy": nil, "confirmedAt": nil,
	}
}

func serve(t *testing.T, deps Deps, method, path, body string) (code int, out map[string]any) {
	t.Helper()
	deps.Now = func() time.Time { return fixedNow }
	if deps.Presigner == nil {
		deps.Presigner = fakePresigner{}
	}
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newTestHandler(config.Config{Stage: "dev"}, deps).ServeHTTP(rec, req)
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return rec.Code, out
}

func TestPostDatasetsCreatesAVersion(t *testing.T) {
	deps := Deps{Datasets: &fakeDatasets{latest: &dataset.Dataset{Version: 1, Status: dataset.StatusReady}}}
	code, body := serve(t, deps, http.MethodPost, "/datasets", `{"id":"online_retail","format":"csv","fileName":"online_retail.csv"}`)
	want := map[string]any{
		"id": "online_retail", "version": 2.0, "status": "PENDING_UPLOAD",
		"upload": map[string]any{
			"url":       "https://landing",
			"fields":    map[string]any{"key": "uploads/online_retail/2/online_retail.csv"},
			"expiresAt": "2026-12-10T10:15:00Z",
		},
	}
	if code != http.StatusCreated {
		t.Fatalf("status = %d, body %v", code, body)
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Fatalf("body mismatch (-want +got):\n%s", diff)
	}
}

func TestPostDatasetsErrors(t *testing.T) {
	tests := []struct {
		name  string
		deps  Deps
		body  string
		code  int
		field string
	}{
		{"bad id", Deps{Datasets: &fakeDatasets{}}, `{"id":"Bad","format":"csv","fileName":"a.csv"}`, 400, "id"},
		{"bad format", Deps{Datasets: &fakeDatasets{}}, `{"id":"retail","format":"xlsx","fileName":"a.csv"}`, 400, "format"},
		{"bad json", Deps{Datasets: &fakeDatasets{}}, `{`, 400, "body"},
		{"busy", Deps{Datasets: &fakeDatasets{latest: &dataset.Dataset{Version: 1, Status: dataset.StatusIngesting}}}, `{"id":"retail","format":"csv","fileName":"a.csv"}`, 409, ""},
		{"lost write", Deps{Datasets: &fakeDatasets{put: dataset.ErrVersionTaken}}, `{"id":"retail","format":"csv","fileName":"a.csv"}`, 409, ""},
		{"store down", Deps{Datasets: &fakeDatasets{err: errors.New("boom")}}, `{"id":"retail","format":"csv","fileName":"a.csv"}`, 500, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := serve(t, tt.deps, http.MethodPost, "/datasets", tt.body)
			if code != tt.code {
				t.Fatalf("status = %d, want %d, body %v", code, tt.code, body)
			}
			if tt.field != "" {
				detail := body["details"].([]any)[0].(map[string]any)
				if detail["field"] != tt.field {
					t.Fatalf("details = %v, want field %s", body["details"], tt.field)
				}
			}
		})
	}
}

func TestGetDataset(t *testing.T) {
	ready := &dataset.Dataset{ID: "retail", Version: 1, Status: dataset.StatusReady, Table: "ceap.ds_retail", RowCount: 3000, ColumnCount: 8}
	failed := &dataset.Dataset{ID: "retail", Version: 2, Status: dataset.StatusFailed, Table: "ceap.ds_retail", Reason: "no data rows"}
	tests := []struct {
		name string
		repo *fakeDatasets
		path string
		code int
		want map[string]any
	}{
		{"ready", &fakeDatasets{latest: ready}, "/datasets/retail", 200, map[string]any{
			"id": "retail", "version": 1.0, "status": "READY", "table": "ceap.ds_retail", "rowCount": 3000.0, "columnCount": 8.0, "reason": nil,
			"schema": noneSchema(),
		}},
		{"failed", &fakeDatasets{latest: failed}, "/datasets/retail", 200, map[string]any{
			"id": "retail", "version": 2.0, "status": "FAILED", "table": "ceap.ds_retail", "rowCount": 0.0, "columnCount": 0.0, "reason": "no data rows",
			"schema": noneSchema(),
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code, body := serve(t, Deps{Datasets: tt.repo}, http.MethodGet, tt.path, "")
			if code != tt.code {
				t.Fatalf("status = %d", code)
			}
			if diff := cmp.Diff(tt.want, body); diff != "" {
				t.Fatalf("body mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestGetDatasetErrors(t *testing.T) {
	tests := []struct {
		name string
		path string
		code int
	}{
		{"missing", "/datasets/retail", 404},
		{"bad id", "/datasets/Retail", 400},
		{"profile missing", "/datasets/retail/profile", 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if code, body := serve(t, Deps{Datasets: &fakeDatasets{}}, http.MethodGet, tt.path, ""); code != tt.code {
				t.Fatalf("status = %d, want %d, body %v", code, tt.code, body)
			}
		})
	}
}

func TestGetDatasetProfile(t *testing.T) {
	mean := 3.5
	columns := []dataset.ColumnProfile{{
		Name: "price", Type: "double", RowCount: 3000, NullCount: 0, NonNullCount: 3000, DistinctCount: 400,
		Mean: &mean, TopValues: []dataset.TopValue{{Value: "2.10", Count: 40}},
		Charts: &dataset.Charts{Histogram: &dataset.Histogram{Low: 1, High: 9, Counts: []int64{10, 20}, Below: 1, Above: 2}},
	}}
	deps := Deps{
		Datasets: &fakeDatasets{latest: &dataset.Dataset{ID: "retail", Version: 1, Status: dataset.StatusReady}},
		Profiles: fakeProfiles{columns: columns},
	}
	code, body := serve(t, deps, http.MethodGet, "/datasets/retail/profile", "")
	want := map[string]any{"id": "retail", "version": 1.0, "columns": []any{map[string]any{
		"name": "price", "type": "double", "rowCount": 3000.0, "nullCount": 0.0, "nonNullCount": 3000.0,
		"distinctCount": 400.0, "min": nil, "max": nil, "mean": 3.5, "masked": false,
		"topValues":  []any{map[string]any{"value": "2.10", "count": 40.0}},
		"histogram":  map[string]any{"low": 1.0, "high": 9.0, "counts": []any{10.0, 20.0}, "below": 1.0, "above": 2.0, "empty": 0.0},
		"rowsPerDay": nil,
	}}}
	if code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Fatalf("body mismatch (-want +got):\n%s", diff)
	}
}

func TestGetDatasetProfileErrors(t *testing.T) {
	profiling := &fakeDatasets{latest: &dataset.Dataset{ID: "retail", Version: 2, Status: dataset.StatusProfiling}}
	ready := &fakeDatasets{latest: &dataset.Dataset{ID: "retail", Version: 2, Status: dataset.StatusReady}}
	code, body := serve(t, Deps{Datasets: profiling}, http.MethodGet, "/datasets/retail/profile", "")
	want := []any{map[string]any{"status": "PROFILING", "version": 2.0}}
	if code != http.StatusConflict || !cmp.Equal(want, body["details"]) {
		t.Fatalf("status = %d, body %v", code, body)
	}
	failing := Deps{Datasets: ready, Profiles: fakeProfiles{err: dataset.ErrQueryFailed}}
	if code, body := serve(t, failing, http.MethodGet, "/datasets/retail/profile", ""); code != http.StatusBadGateway || body["code"] != "query_failed" {
		t.Fatalf("status = %d, body %v", code, body)
	}
}

func TestPostDatasetsWithoutBody(t *testing.T) {
	_, err := NewServer(config.Config{}, Deps{}).PostDatasets(context.Background(), gen.PostDatasetsRequestObject{})
	if !errors.Is(err, dataset.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}
