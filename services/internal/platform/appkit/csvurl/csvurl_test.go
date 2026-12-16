package csvurl

import (
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/quannh0308/ceap/services/internal/platform/app"
)

const sampleCSV = "invoice,stock_code,description\n1,85123A,WHITE HEART\n2,71053,\n"

type received struct {
	fields        map[string]string
	file          string
	contentLength int64
	chunked       bool
}

func newSource(t *testing.T, got *received, uploadStatus int) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /retail.csv", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, sampleCSV) })
	mux.HandleFunc("GET /missing.csv", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNotFound) })
	mux.HandleFunc("GET /chunked.csv", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, sampleCSV)
		w.(http.Flusher).Flush()
		_, _ = io.WriteString(w, sampleCSV)
	})
	mux.HandleFunc("GET /empty.csv", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /retail.csv.gz", func(w http.ResponseWriter, _ *http.Request) {
		gz := gzip.NewWriter(w)
		_, _ = io.WriteString(gz, sampleCSV)
		_ = gz.Close()
	})
	mux.HandleFunc("GET /broken.csv.gz", func(w http.ResponseWriter, _ *http.Request) { _, _ = io.WriteString(w, sampleCSV) })
	mux.HandleFunc("GET /redirect.csv", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "https://elsewhere.example.org/retail.csv", http.StatusFound)
	})
	mux.HandleFunc("POST /upload", func(w http.ResponseWriter, r *http.Request) {
		got.contentLength, got.chunked = r.ContentLength, len(r.TransferEncoding) > 0
		if err := r.ParseMultipartForm(1 << 20); err != nil {
			t.Errorf("parse form: %v", err)
		}
		got.fields = map[string]string{}
		for k, v := range r.MultipartForm.Value {
			got.fields[k] = v[0]
		}
		f, _, err := r.FormFile("file")
		if err == nil {
			raw, _ := io.ReadAll(f)
			got.file = string(raw)
		}
		w.WriteHeader(uploadStatus)
	})
	srv := httptest.NewTLSServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func buildRequest(srv *httptest.Server, path string) app.ConnectorRequest {
	return app.ConnectorRequest{
		Contract: 1, RunID: "r1", DatasetID: "online_retail", Version: 3, MaxBytes: 1 << 20,
		Upload: app.UploadTarget{URL: srv.URL + "/upload", Fields: map[string]string{"key": "uploads/online_retail/3/connector.csv", "policy": "p"}},
		Config: map[string]string{URLKey: srv.URL + path},
	}
}

func buildDeps(t *testing.T, srv *httptest.Server) Deps {
	t.Helper()
	return Deps{Transport: srv.Client().Transport, Hosts: []string{"127.0.0.1"}, TempDir: t.TempDir()}
}

func readError(t *testing.T, reply app.ChannelReply) string {
	t.Helper()
	var body map[string]string
	if err := json.Unmarshal(reply.Result, &body); err != nil {
		t.Fatal(err)
	}
	return body["error"]
}

func TestPullCSVStreamsTheFileIntoThePresignedPost(t *testing.T) {
	var got received
	srv := newSource(t, &got, http.StatusNoContent)
	deps := buildDeps(t, srv)
	reply, err := PullCSV(context.Background(), deps, buildRequest(srv, "/retail.csv"))
	if err != nil || reply.Status != app.StatusSent {
		t.Fatalf("reply %+v %s err %v", reply, reply.Result, err)
	}
	if got.file != sampleCSV || got.fields["key"] != "uploads/online_retail/3/connector.csv" || got.fields["policy"] != "p" {
		t.Fatalf("received %+v", got)
	}
	if got.chunked || got.contentLength <= int64(len(sampleCSV)) {
		t.Fatalf("the upload must carry a length: %+v", got)
	}
	if left, _ := os.ReadDir(deps.TempDir); len(left) != 0 {
		t.Fatalf("temp files left: %v", left)
	}
}

func TestPullCSVUnpacksAGzipSource(t *testing.T) {
	var got received
	srv := newSource(t, &got, http.StatusNoContent)
	reply, err := PullCSV(context.Background(), buildDeps(t, srv), buildRequest(srv, "/retail.csv.gz"))
	if err != nil || reply.Status != app.StatusSent || got.file != sampleCSV {
		t.Fatalf("reply %+v %s err %v file %q", reply, reply.Result, err, got.file)
	}
	reply, err = PullCSV(context.Background(), buildDeps(t, srv), buildRequest(srv, "/broken.csv.gz"))
	if err != nil || reply.Status != app.StatusFailed || !strings.Contains(readError(t, reply), "gzip") {
		t.Fatalf("reply %+v %s err %v", reply, reply.Result, err)
	}
}

func TestPullCSVFails(t *testing.T) {
	cases := []struct {
		name   string
		edit   func(*app.ConnectorRequest, *Deps)
		reason string
	}{
		{"http url", func(r *app.ConnectorRequest, _ *Deps) { r.Config[URLKey] = "http://127.0.0.1/retail.csv" }, "https"},
		{"no url", func(r *app.ConnectorRequest, _ *Deps) { delete(r.Config, URLKey) }, "https"},
		{"host not allowed", func(_ *app.ConnectorRequest, d *Deps) { d.Hosts = []string{"data.example.org"} }, "allow list"},
		{"source 404", func(r *app.ConnectorRequest, _ *Deps) {
			r.Config[URLKey] = strings.Replace(r.Config[URLKey], "retail", "missing", 1)
		}, "status 404"},
		{"empty file", func(r *app.ConnectorRequest, _ *Deps) {
			r.Config[URLKey] = strings.Replace(r.Config[URLKey], "retail", "empty", 1)
		}, "empty file"},
		{"redirect elsewhere", func(r *app.ConnectorRequest, _ *Deps) {
			r.Config[URLKey] = strings.Replace(r.Config[URLKey], "retail", "redirect", 1)
		}, "allow list"},
		{"too large", func(r *app.ConnectorRequest, _ *Deps) { r.MaxBytes = 10 }, "ingest limit"},
		{"too large without a length", func(r *app.ConnectorRequest, _ *Deps) {
			r.MaxBytes, r.Config[URLKey] = int64(len(sampleCSV)+5), strings.Replace(r.Config[URLKey], "retail", "chunked", 1)
		}, "more than"},
		{"bad upload url", func(r *app.ConnectorRequest, _ *Deps) { r.Upload.URL = "http://127.0.0.1/upload" }, "upload target"},
		{"no temp dir", func(_ *app.ConnectorRequest, d *Deps) { d.TempDir = "/does/not/exist" }, "temp file"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var got received
			srv := newSource(t, &got, http.StatusNoContent)
			req, deps := buildRequest(srv, "/retail.csv"), buildDeps(t, srv)
			tc.edit(&req, &deps)
			reply, err := PullCSV(context.Background(), deps, req)
			if err != nil || reply.Status != app.StatusFailed || !strings.Contains(readError(t, reply), tc.reason) {
				t.Fatalf("reply %+v %s err %v", reply, reply.Result, err)
			}
			if got.file != "" {
				t.Fatalf("a failed pull uploaded %q", got.file)
			}
		})
	}
}

func TestPullCSVReportsARefusedUpload(t *testing.T) {
	var got received
	srv := newSource(t, &got, http.StatusBadRequest)
	reply, err := PullCSV(context.Background(), buildDeps(t, srv), buildRequest(srv, "/retail.csv"))
	if err != nil || reply.Status != app.StatusFailed || !strings.Contains(readError(t, reply), "upload: status 400") {
		t.Fatalf("reply %+v %s err %v", reply, reply.Result, err)
	}
}

func TestCheckURL(t *testing.T) {
	if _, err := checkURL("https://data.example.org/a.csv"); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{"", "ftp://x/a", "https://", "::"} {
		if _, err := checkURL(raw); !errors.Is(err, ErrBadURL) {
			t.Errorf("%q: err %v", raw, err)
		}
	}
}
