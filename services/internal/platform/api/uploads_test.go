package api

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

type fakeParts struct {
	listed    []dataset.Part
	completed []dataset.Part
	aborted   int
}

func (f *fakeParts) StartUpload(context.Context, string) (string, error) { return "up-1", nil }

func (f *fakeParts) PresignPart(_ context.Context, key, _ string, part int, _ time.Duration) (string, error) {
	return "https://landing/" + key + "?partNumber=" + string(rune('0'+part)), nil
}

func (f *fakeParts) ListParts(context.Context, string, string) ([]dataset.Part, error) {
	return f.listed, nil
}

func (f *fakeParts) CompleteUpload(_ context.Context, _, _ string, parts []dataset.Part) error {
	f.completed = parts
	return nil
}

func (f *fakeParts) AbortUpload(context.Context, string, string) error {
	f.aborted++
	return nil
}

type fakeFailer struct{ reason string }

func (f *fakeFailer) FailPendingVersion(_ context.Context, _ string, _ int, reason string, _ time.Time) error {
	f.reason = reason
	return nil
}

const twoGiBAndOne = int64(2<<30) + 1

func pendingUpload() *fakeDatasets {
	up := &dataset.MultipartUpload{ID: "up-1", Key: "uploads/trips/3/trips.csv", Size: twoGiBAndOne, PartSize: 64 << 20, PartCount: 33}
	return &fakeDatasets{latest: &dataset.Dataset{ID: "trips", Version: 3, Status: dataset.StatusPendingUpload, Multipart: up}}
}

func heldParts() []dataset.Part {
	parts := make([]dataset.Part, 33)
	for i := range parts {
		parts[i] = dataset.Part{Number: i + 1, ETag: `"e"`, Size: 64 << 20}
	}
	parts[32].Size = 1
	return parts
}

func TestPostDatasetsOpensAnUploadInPartsOver1GiB(t *testing.T) {
	deps := Deps{Datasets: &fakeDatasets{latest: &dataset.Dataset{Version: 2, Status: dataset.StatusReady}}, Uploads: UploadDeps{Parts: &fakeParts{}}}
	code, body := serve(t, deps, http.MethodPost, "/datasets", `{"id":"trips","format":"csv","fileName":"trips.csv","size":6442450944}`)
	up, _ := body["multipart"].(map[string]any)
	if code != http.StatusCreated || body["upload"] != nil || up["uploadId"] != "up-1" || up["partCount"] != 96.0 || up["partSize"] != 67108864.0 {
		t.Fatalf("status %d body %v", code, body)
	}
	deps.Uploads.MaxBytes = 2 << 30
	code, body = serve(t, deps, http.MethodPost, "/datasets", `{"id":"trips","format":"csv","fileName":"trips.csv","size":6442450944}`)
	if code != http.StatusBadRequest || !strings.Contains(body["message"].(string), "size") {
		t.Fatalf("over the cap: status %d body %v", code, body)
	}
}

func TestUploadPartsCompleteAndRead(t *testing.T) {
	parts := &fakeParts{listed: heldParts()}
	deps := Deps{Datasets: pendingUpload(), Uploads: UploadDeps{Parts: parts}}
	code, body := serve(t, deps, http.MethodPost, "/datasets/trips/upload/parts", `{"version":3,"partNumbers":[1,33]}`)
	urls, _ := body["urls"].([]any)
	if code != http.StatusOK || len(urls) != 2 || body["expiresAt"] != "2026-12-10T11:00:00Z" {
		t.Fatalf("parts: status %d body %v", code, body)
	}
	code, body = serve(t, deps, http.MethodGet, "/datasets/trips/upload?version=3", "")
	if code != http.StatusOK || len(body["parts"].([]any)) != 33 {
		t.Fatalf("read: status %d body %v", code, body)
	}
	list := make([]string, 33)
	for i := range list {
		list[i] = `{"part":` + strconv.Itoa(i+1) + `,"etag":"e"}`
	}
	code, body = serve(t, deps, http.MethodPost, "/datasets/trips/upload/complete", `{"version":3,"parts":[`+strings.Join(list, ",")+`]}`)
	if code != http.StatusAccepted || len(parts.completed) != 33 {
		t.Fatalf("complete: status %d body %v", code, body)
	}
	parts.listed, parts.completed = heldParts()[1:], nil
	code, body = serve(t, deps, http.MethodPost, "/datasets/trips/upload/complete", `{"version":3,"parts":[`+strings.Join(list, ",")+`]}`)
	if code != http.StatusBadRequest || !strings.Contains(body["message"].(string), "part 1 is not uploaded") || parts.completed != nil {
		t.Fatalf("missing part: status %d body %v", code, body)
	}
}

func TestAbortUploadDropsThePartsAndFailsTheVersion(t *testing.T) {
	parts, failer := &fakeParts{}, &fakeFailer{}
	deps := Deps{Datasets: pendingUpload(), Uploads: UploadDeps{Parts: parts, Versions: failer}, Now: func() time.Time { return fixedNow }}
	rec := httptest.NewRecorder()
	newTestHandler(config.Config{Stage: "dev"}, deps).ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/datasets/trips/upload?version=3", http.NoBody))
	if rec.Code != http.StatusNoContent || parts.aborted != 1 || failer.reason != "the upload was cancelled" {
		t.Fatalf("status %d aborted %d reason %q", rec.Code, parts.aborted, failer.reason)
	}
	code, body := serve(t, Deps{Datasets: &fakeDatasets{latest: &dataset.Dataset{ID: "trips", Version: 3, Status: dataset.StatusReady}}, Uploads: deps.Uploads}, http.MethodDelete, "/datasets/trips/upload?version=3", "")
	if code != http.StatusConflict {
		t.Fatalf("a ready version: status %d body %v", code, body)
	}
}
