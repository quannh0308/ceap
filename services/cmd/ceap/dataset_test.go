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
	"sync"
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
			_ = json.NewEncoder(w).Encode(gen.DatasetUpload{Id: "retail", Version: 1, Upload: &gen.PresignedPost{Url: srv.URL + "/upload", Fields: map[string]string{"key": "k"}}})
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

type multipartStage struct {
	mu         sync.Mutex
	url        string
	registered bool
	size       int64
	held       []gen.UploadedPart
	put        []string
	completed  []gen.UploadedPart
}

func newMultipartStage(t *testing.T, held ...gen.UploadedPart) *multipartStage {
	t.Helper()
	st := &multipartStage{held: held}
	up := gen.MultipartUpload{UploadId: "up", Key: "uploads/retail/2/retail.csv", Size: 250, PartSize: 100, PartCount: 3}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/datasets" && r.Method == http.MethodPost:
			var reg gen.DatasetRegistration
			_ = json.NewDecoder(r.Body).Decode(&reg)
			st.registered, st.size = true, *reg.Size
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(gen.DatasetUpload{Id: "retail", Version: 2, Status: gen.PENDINGUPLOAD, Multipart: &up})
		case r.URL.Path == "/datasets/retail/upload":
			_ = json.NewEncoder(w).Encode(gen.UploadState{Id: "retail", Version: 2, Multipart: up, Parts: st.held})
		case r.URL.Path == "/datasets/retail/upload/parts":
			var req gen.UploadPartsRequest
			_ = json.NewDecoder(r.Body).Decode(&req)
			out := gen.UploadPartURLs{ExpiresAt: time.Date(2026, 12, 17, 8, 0, 0, 0, time.UTC)}
			for _, n := range req.PartNumbers {
				out.Urls = append(out.Urls, gen.UploadPartURL{Part: n, Url: "http://" + r.Host + "/part?n=" + string(rune('0'+n))})
			}
			_ = json.NewEncoder(w).Encode(out)
		case r.URL.Path == "/part" && r.Method == http.MethodPut:
			st.mu.Lock()
			st.put = append(st.put, r.URL.Query().Get("n"))
			st.mu.Unlock()
			w.Header().Set("ETag", `"e`+r.URL.Query().Get("n")+`"`)
		case r.URL.Path == "/datasets/retail/upload/complete":
			var req gen.UploadComplete
			_ = json.NewDecoder(r.Body).Decode(&req)
			st.completed = req.Parts
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(gen.DatasetUpload{Id: "retail", Version: 2, Status: gen.PENDINGUPLOAD})
		default:
			_ = json.NewEncoder(w).Encode(gen.Dataset{Id: "retail", Version: 2, Status: gen.READY})
		}
	}))
	t.Cleanup(srv.Close)
	st.url = srv.URL
	return st
}

func writeBigFile(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "retail.csv")
	if err := os.WriteFile(path, bytes.Repeat([]byte("a"), 250), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUploadDatasetPutsAFileOverTheLimitInParts(t *testing.T) {
	st := newMultipartStage(t)
	api, err := client.NewAPI(http.DefaultClient, st.url, "token")
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	f := datasetFlags{id: "retail", args: []string{writeBigFile(t)}}
	if err := uploadDataset(context.Background(), api, f, &instantClock{}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if !st.registered || st.size != 250 || len(st.put) != 3 || len(st.completed) != 3 || st.completed[2].Etag != `"e3"` {
		t.Fatalf("registered %v size %d put %v completed %+v", st.registered, st.size, st.put, st.completed)
	}
	if !strings.Contains(stderr.String(), "part 3 of 3") || !strings.Contains(stdout.String(), "READY") {
		t.Fatalf("stderr %s stdout %s", stderr.String(), stdout.String())
	}
}

func TestUploadDatasetResumesAVersionFromThePartsHeld(t *testing.T) {
	size := int64(100)
	st := newMultipartStage(t, gen.UploadedPart{Part: 1, Etag: `"held"`, Size: &size})
	api, err := client.NewAPI(http.DefaultClient, st.url, "token")
	if err != nil {
		t.Fatal(err)
	}
	var stdout, stderr bytes.Buffer
	f := datasetFlags{id: "retail", version: 2, args: []string{writeBigFile(t)}}
	if err := uploadDataset(context.Background(), api, f, &instantClock{}, &stdout, &stderr); err != nil {
		t.Fatal(err)
	}
	if st.registered || len(st.put) != 2 || st.completed[0].Etag != `"held"` {
		t.Fatalf("registered %v put %v completed %+v", st.registered, st.put, st.completed)
	}
}
