package client

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

func startHealthServer(t *testing.T) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/health" || r.Header.Get("Authorization") != "Bearer good" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"code":"unauthorized","message":"Unauthorized","details":[]}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","stage":"dev","version":"3f2c1ab"}`))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestFetchHealth(t *testing.T) {
	srv := startHealthServer(t)
	got, err := FetchHealth(context.Background(), srv.Client(), srv.URL, "good")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != "ok" || got.Stage != "dev" || got.Version != "3f2c1ab" {
		t.Fatalf("health = %+v", got)
	}
}

func TestFetchHealthFailures(t *testing.T) {
	srv := startHealthServer(t)
	tests := []struct {
		name  string
		url   string
		token string
	}{
		{"bad token", srv.URL, "bad"},
		{"no token", srv.URL, ""},
		{"bad url", "://nope", "good"},
		{"server down", "http://127.0.0.1:1", "good"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, err := FetchHealth(context.Background(), srv.Client(), tt.url, tt.token); err == nil {
				t.Fatal("want an error")
			}
		})
	}
}

func TestFetchHealthReportsTheStatus(t *testing.T) {
	srv := startHealthServer(t)
	_, err := FetchHealth(context.Background(), srv.Client(), srv.URL, "bad")
	if !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v, want ErrUnexpectedStatus", err)
	}
}
