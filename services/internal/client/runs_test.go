package client

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/quannh0308/ceap/services/internal/client/gen"
)

func TestStartPreview(t *testing.T) {
	api, seen := serveJSON(t, http.StatusAccepted, gen.RunAccepted{RunId: "R1", Status: "running"})
	day := "2026-12-09"
	got, err := api.StartPreview(context.Background(), "catalog-fill", gen.PreviewRequest{RunDay: &day})
	if err != nil || got.RunId != "R1" || seen.URL.Path != "/programs/catalog-fill/preview" || seen.Method != http.MethodPost {
		t.Fatalf("got %+v, err %v, %s %s", got, err, seen.Method, seen.URL.Path)
	}
	busy, _ := serveJSON(t, http.StatusConflict, gen.Error{Code: "run_in_progress", Details: []any{map[string]string{"runId": "R0"}}})
	_, err = busy.StartPreview(context.Background(), "catalog-fill", gen.PreviewRequest{})
	var apiErr *APIError
	if !errors.As(err, &apiErr) || apiErr.Body.Code != "run_in_progress" {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchRun(t *testing.T) {
	api, seen := serveJSON(t, http.StatusOK, gen.Run{RunId: "R1", Status: "succeeded"})
	got, err := api.FetchRun(context.Background(), "R1")
	if err != nil || got.Status != "succeeded" || seen.URL.Path != "/runs/R1" {
		t.Fatalf("got %+v, err %v, path %s", got, err, seen.URL.Path)
	}
	missing, _ := serveJSON(t, http.StatusNotFound, gen.Error{Code: "run_not_found"})
	if _, err := missing.FetchRun(context.Background(), "R9"); !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v", err)
	}
}
