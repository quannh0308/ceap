package client

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func serveModels(t *testing.T) *API {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.Method + " " + r.URL.Path {
		case "GET /models/m":
			_, _ = w.Write([]byte(`{"name":"m","program":"p","versions":[]}`))
		case "GET /programs/p/candidates":
			_, _ = w.Write([]byte(`{"program":"p","candidates":[],"champions":{},"sets":[],"drift":{"week":"2026-12-14","limit":0.2,"features":[]}}`))
		case "POST /models/m/train":
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"executionId":"e1"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"code":"model_not_found","message":"x","details":[]}`))
		}
	}))
	t.Cleanup(srv.Close)
	api, err := NewAPI(srv.Client(), srv.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	return api
}

func TestModelCalls(t *testing.T) {
	api := serveModels(t)
	ctx := context.Background()
	if m, err := api.FetchModel(ctx, "m"); err != nil || m.Program != "p" {
		t.Fatalf("model %+v err %v", m, err)
	}
	if id, err := api.StartTraining(ctx, "m"); err != nil || id != "e1" {
		t.Fatalf("id %q err %v", id, err)
	}
	if b, err := api.FetchCandidates(ctx, "p"); err != nil || b.Drift == nil || b.Drift.Week != "2026-12-14" {
		t.Fatalf("board %+v err %v", b, err)
	}
	if _, err := api.FetchCandidates(ctx, "ghost"); err == nil {
		t.Fatal("want an error")
	}
	if _, err := api.FetchModel(ctx, "ghost"); err == nil {
		t.Fatal("want an error")
	}
	if _, err := api.StartTraining(ctx, "ghost"); err == nil {
		t.Fatal("want an error")
	}
}
