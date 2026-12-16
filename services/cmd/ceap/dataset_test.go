package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

type instantClock struct{ now time.Time }

func (c *instantClock) Now() time.Time { return c.now }

func (c *instantClock) Sleep(_ context.Context, d time.Duration) error {
	c.now = c.now.Add(d)
	return nil
}

func TestParseDatasetFlagsAcceptsFlagsAfterTheFile(t *testing.T) {
	f, err := parseDatasetFlags([]string{"data.csv", "--id", "retail", "--stage", "dev", "--profile"})
	if err != nil {
		t.Fatal(err)
	}
	want := datasetFlags{stage: "dev", id: "retail", profile: true, args: []string{"data.csv"}}
	if diff := cmp.Diff(want, f, cmp.AllowUnexported(datasetFlags{})); diff != "" {
		t.Fatalf("flags mismatch (-want +got):\n%s", diff)
	}
	if _, err := parseDatasetFlags([]string{"data.csv", "--stage", "Bad"}); err == nil {
		t.Fatal("want a stage error")
	}
}

func TestPickFormat(t *testing.T) {
	tests := []struct {
		path, flag string
		want       gen.DatasetFormat
		ok         bool
	}{
		{"a.CSV", "", gen.Csv, true},
		{"a.parquet", "", gen.Parquet, true},
		{"a.txt", "csv", gen.Csv, true},
		{"a.xlsx", "", "", false},
	}
	for _, tt := range tests {
		got, err := pickFormat(tt.path, tt.flag)
		if got != tt.want || (err == nil) != tt.ok {
			t.Fatalf("pickFormat(%q, %q) = %q, %v", tt.path, tt.flag, got, err)
		}
	}
}

func newFakeStage(t *testing.T, final gen.DatasetStatus) string {
	t.Helper()
	polls := 0
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/datasets" && r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(gen.DatasetUpload{Id: "retail", Version: 1, Upload: gen.PresignedPost{Url: srv.URL + "/upload", Fields: map[string]string{"key": "k"}}})
		case r.URL.Path == "/upload":
			w.WriteHeader(http.StatusNoContent)
		default:
			polls++
			status := gen.INGESTING
			if polls > 2 {
				status = final
			}
			reason := "no data rows"
			_ = json.NewEncoder(w).Encode(gen.Dataset{Id: "retail", Version: 1, Status: status, Reason: &reason})
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func TestUploadDataset(t *testing.T) {
	path := filepath.Join(t.TempDir(), "retail.csv")
	if err := os.WriteFile(path, []byte("a\n1\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, final := range []gen.DatasetStatus{gen.READY, gen.FAILED} {
		t.Run(string(final), func(t *testing.T) {
			api, err := client.NewAPI(http.DefaultClient, newFakeStage(t, final), "token")
			if err != nil {
				t.Fatal(err)
			}
			var stdout, stderr bytes.Buffer
			f := datasetFlags{id: "retail", args: []string{path}}
			err = uploadDataset(context.Background(), api, f, &instantClock{}, &stdout, &stderr)
			if (err == nil) != (final == gen.READY) || !strings.Contains(stdout.String(), string(final)) {
				t.Fatalf("err = %v stdout %s", err, stdout.String())
			}
		})
	}
}

func TestShowDataset(t *testing.T) {
	api, err := client.NewAPI(http.DefaultClient, newFakeStage(t, gen.READY), "token")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := showDataset(context.Background(), api, "retail", false, &out); err != nil || !strings.Contains(out.String(), `"id": "retail"`) {
		t.Fatalf("err = %v out %s", err, out.String())
	}
}
