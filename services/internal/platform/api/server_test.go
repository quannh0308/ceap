package api

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/config"
)

func TestGetHealth(t *testing.T) {
	tests := []struct {
		name string
		cfg  config.Config
		want gen.GetHealthResponseObject
	}{
		{
			name: "dev stage",
			cfg:  config.Config{Stage: "dev", Version: "3f2c1ab"},
			want: gen.GetHealth200JSONResponse{Status: gen.HealthStatusOk, Stage: "dev", Version: "3f2c1ab"},
		},
		{
			name: "prod stage",
			cfg:  config.Config{Stage: "prod", Version: "v1"},
			want: gen.GetHealth200JSONResponse{Status: gen.HealthStatusOk, Stage: "prod", Version: "v1"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := NewServer(tt.cfg, Deps{}).GetHealth(context.Background(), gen.GetHealthRequestObject{})
			if err != nil {
				t.Fatal(err)
			}
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Fatalf("GetHealth mismatch (-want +got):\n%s", diff)
			}
		})
	}
}

func TestHandlerServesHealthAsJSON(t *testing.T) {
	handler := newTestHandler(config.Config{Stage: "dev", Version: "3f2c1ab"}, Deps{})
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", http.NoBody))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	var body map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"status": "ok", "stage": "dev", "version": "3f2c1ab"}
	if diff := cmp.Diff(want, body); diff != "" {
		t.Fatalf("body mismatch (-want +got):\n%s", diff)
	}
}

func TestHandlerRejectsUnknownRoute(t *testing.T) {
	rec := httptest.NewRecorder()
	newTestHandler(config.Config{}, Deps{}).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/nope", http.NoBody))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status = %d, want 404", rec.Code)
	}
}

func newTestHandler(cfg config.Config, deps Deps) http.Handler {
	return NewHandler(Guard(cfg, deps, nil, nil))
}
