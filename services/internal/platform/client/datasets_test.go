package client

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func serveJSON(t *testing.T, status int, body any) (*API, *http.Request) {
	t.Helper()
	seen := &http.Request{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*seen = *r.Clone(context.Background())
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_ = json.NewEncoder(w).Encode(body)
	}))
	t.Cleanup(srv.Close)
	api, err := NewAPI(srv.Client(), srv.URL, "id-token")
	if err != nil {
		t.Fatal(err)
	}
	return api, seen
}

func TestRegisterDataset(t *testing.T) {
	want := gen.DatasetUpload{Id: "retail", Version: 2, Status: gen.PENDINGUPLOAD, Upload: &gen.PresignedPost{Url: "https://s3", Fields: map[string]string{"key": "k"}}}
	api, seen := serveJSON(t, http.StatusCreated, want)
	got, err := api.RegisterDataset(context.Background(), gen.DatasetRegistration{Id: "retail", Format: gen.Csv, FileName: "r.csv"})
	if err != nil {
		t.Fatal(err)
	}
	if seen.Method != http.MethodPost || seen.URL.Path != "/datasets" || seen.Header.Get("Authorization") != "Bearer id-token" {
		t.Fatalf("request = %s %s %q", seen.Method, seen.URL.Path, seen.Header.Get("Authorization"))
	}
	if diff := cmp.Diff(want.Upload.Fields, got.Upload.Fields); diff != "" || got.Version != 2 {
		t.Fatalf("got %+v", got)
	}
}

func TestAPIErrorTextNamesEachProblem(t *testing.T) {
	err := &APIError{Status: 400, Body: &gen.Error{Code: "invalid_program", Message: "1 problem", Details: []any{"app data-fix is not installed"}}}
	if got := err.Error(); !strings.Contains(got, "app data-fix is not installed") {
		t.Fatalf("got %q", got)
	}
}

func TestAPIErrorsCarryTheBody(t *testing.T) {
	body := gen.Error{Code: "conflict", Message: "busy", Details: []any{}}
	tests := []struct {
		name string
		call func(*API) error
	}{
		{"register", func(a *API) error {
			_, err := a.RegisterDataset(context.Background(), gen.DatasetRegistration{Id: "retail"})
			return err
		}},
		{"fetch", func(a *API) error { _, err := a.FetchDataset(context.Background(), "retail"); return err }},
		{"profile", func(a *API) error { _, err := a.FetchDatasetProfile(context.Background(), "retail"); return err }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			status := map[string]int{"register": 409, "fetch": 404, "profile": 409}[tt.name]
			api, _ := serveJSON(t, status, body)
			err := tt.call(api)
			var apiErr *APIError
			if !errors.As(err, &apiErr) || apiErr.Body.Code != "conflict" || !errors.Is(err, ErrUnexpectedStatus) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestAPIErrorWithoutBody(t *testing.T) {
	api, _ := serveJSON(t, http.StatusInternalServerError, map[string]string{})
	_, err := api.FetchDataset(context.Background(), "retail")
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchDatasetAndProfile(t *testing.T) {
	api, seen := serveJSON(t, http.StatusOK, gen.Dataset{Id: "retail", Status: gen.READY, RowCount: 3000})
	d, err := api.FetchDataset(context.Background(), "retail")
	if err != nil || d.RowCount != 3000 || seen.URL.Path != "/datasets/retail" {
		t.Fatalf("d = %+v err = %v path %s", d, err, seen.URL.Path)
	}
	api, seen = serveJSON(t, http.StatusOK, gen.DatasetProfile{Id: "retail", Columns: []gen.ColumnProfile{{Name: "a"}}})
	p, err := api.FetchDatasetProfile(context.Background(), "retail")
	if err != nil || len(p.Columns) != 1 || seen.URL.Path != "/datasets/retail/profile" {
		t.Fatalf("p = %+v err = %v", p, err)
	}
}

func TestUploadFileSendsFieldsThenFile(t *testing.T) {
	var fields map[string]string
	var content string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ContentLength <= 0 {
			t.Errorf("content length = %d", r.ContentLength)
		}
		reader, err := r.MultipartReader()
		if err != nil {
			t.Fatal(err)
		}
		fields = map[string]string{}
		for part, err := reader.NextPart(); err == nil; part, err = reader.NextPart() {
			data, _ := io.ReadAll(part)
			if part.FormName() == "file" {
				content = string(data)
				continue
			}
			fields[part.FormName()] = string(data)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer srv.Close()
	upload := gen.PresignedPost{Url: srv.URL, Fields: map[string]string{"key": "uploads/r/1/r.csv", "policy": "p"}}
	if err := UploadFile(context.Background(), srv.Client(), upload, "r.csv", strings.NewReader("a,b\n1,2\n"), 8); err != nil {
		t.Fatal(err)
	}
	if content != "a,b\n1,2\n" || !cmp.Equal(upload.Fields, fields) {
		t.Fatalf("fields %v content %q", fields, content)
	}
}

func TestUploadFileReportsS3Errors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = io.WriteString(w, "<Error>Policy expired</Error>")
	}))
	defer srv.Close()
	err := UploadFile(context.Background(), srv.Client(), gen.PresignedPost{Url: srv.URL}, "r.csv", strings.NewReader("x"), 1)
	if !errors.Is(err, ErrUnexpectedStatus) || !strings.Contains(err.Error(), "Policy expired") {
		t.Fatalf("err = %v", err)
	}
	if err := UploadFile(context.Background(), srv.Client(), gen.PresignedPost{Url: "://bad"}, "r.csv", strings.NewReader("x"), 1); err == nil {
		t.Fatal("want an error for a bad URL")
	}
}

type fakeClock struct {
	now    time.Time
	sleeps int
	err    error
}

func (c *fakeClock) Now() time.Time { return c.now }

func (c *fakeClock) Sleep(_ context.Context, d time.Duration) error {
	c.sleeps++
	c.now = c.now.Add(d)
	return c.err
}

func fetchSequence(statuses ...gen.DatasetStatus) func(context.Context) (gen.Dataset, error) {
	return func(context.Context) (gen.Dataset, error) {
		status := statuses[0]
		if len(statuses) > 1 {
			statuses = statuses[1:]
		}
		return gen.Dataset{Id: "retail", Status: status}, nil
	}
}

func TestWaitForDataset(t *testing.T) {
	start := time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name   string
		fetch  func(context.Context) (gen.Dataset, error)
		want   gen.DatasetStatus
		err    error
		sleeps int
	}{
		{"ready", fetchSequence(gen.PENDINGUPLOAD, gen.INGESTING, gen.PROFILING, gen.READY), gen.READY, nil, 3},
		{"failed", fetchSequence(gen.INGESTING, gen.FAILED), gen.FAILED, nil, 1},
		{"timeout", fetchSequence(gen.INGESTING), gen.INGESTING, ErrWaitTimeout, 90},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			clock := &fakeClock{now: start}
			got, err := WaitForDataset(context.Background(), tt.fetch, clock, WaitLimit)
			if got.Status != tt.want || !errors.Is(err, tt.err) || (tt.err == nil && err != nil) || clock.sleeps != tt.sleeps {
				t.Fatalf("status %s err %v sleeps %d", got.Status, err, clock.sleeps)
			}
		})
	}
}

func TestWaitForDatasetStopsOnErrors(t *testing.T) {
	boom := errors.New("boom")
	failing := func(context.Context) (gen.Dataset, error) { return gen.Dataset{}, boom }
	if _, err := WaitForDataset(context.Background(), failing, &fakeClock{}, WaitLimit); !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
	clock := &fakeClock{err: context.Canceled}
	if _, err := WaitForDataset(context.Background(), fetchSequence(gen.INGESTING), clock, WaitLimit); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}
