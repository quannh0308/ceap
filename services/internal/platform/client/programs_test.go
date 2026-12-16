package client

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func TestCreateProgram(t *testing.T) {
	want := gen.ProgramCreated{Id: "catalog-fill", Version: 3, Hash: "sha256:1", Warnings: []gen.ProgramIssue{}}
	for _, tt := range []struct {
		status  int
		created bool
	}{{http.StatusCreated, true}, {http.StatusOK, false}} {
		api, seen := serveJSON(t, tt.status, want)
		got, created, err := api.CreateProgram(context.Background(), "spec", "sql")
		if err != nil || created != tt.created || seen.URL.Path != "/programs" {
			t.Fatalf("status %d: created %v, err %v, path %s", tt.status, created, err, seen.URL.Path)
		}
		if diff := cmp.Diff(want, got); diff != "" {
			t.Fatalf("mismatch (-want +got):\n%s", diff)
		}
	}
}

func TestCreateProgramReadsProblems(t *testing.T) {
	body := gen.Error{Code: "invalid_program", Message: "2 problems", Details: []any{
		map[string]string{"path": "holdout", "message": "must be between 0.01 and 0.5"}, "junk",
	}}
	api, _ := serveJSON(t, http.StatusBadRequest, body)
	_, _, err := api.CreateProgram(context.Background(), "spec", "sql")
	want := []gen.ProgramIssue{{Path: "holdout", Message: "must be between 0.01 and 0.5"}}
	if diff := cmp.Diff(want, ReadProblems(err)); diff != "" {
		t.Fatalf("problems mismatch (-want +got):\n%s", diff)
	}
	if ReadProblems(errors.New("x")) != nil {
		t.Fatal("a plain error has problems")
	}
	conflict, _ := serveJSON(t, http.StatusConflict, gen.Error{Code: "version_conflict"})
	if _, _, err := conflict.CreateProgram(context.Background(), "s", "q"); ReadProblems(err) != nil || !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v", err)
	}
}

func TestFetchProgram(t *testing.T) {
	want := gen.ProgramVersion{Id: "catalog-fill", Version: 2, Hash: "sha256:2"}
	api, seen := serveJSON(t, http.StatusOK, want)
	version := 2
	got, err := api.FetchProgram(context.Background(), "catalog-fill", &version)
	if err != nil || got.Hash != want.Hash || seen.URL.RawQuery != "version=2" {
		t.Fatalf("got %+v, err %v, query %q", got, err, seen.URL.RawQuery)
	}
	missing, _ := serveJSON(t, http.StatusNotFound, gen.Error{Code: "program_not_found"})
	if _, err := missing.FetchProgram(context.Background(), "x", nil); !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v", err)
	}
}

func TestDraftProgram(t *testing.T) {
	want := gen.ProgramDraft{SpecYaml: "program: x\n", GapsSql: "SELECT 1", Problems: []gen.ProgramIssue{}, Warnings: []gen.ProgramIssue{}}
	api, seen := serveJSON(t, http.StatusOK, want)
	template := "catalog-fill"
	got, err := api.DraftProgram(context.Background(), gen.ProgramDraftRequest{DatasetId: "online_retail", Template: &template})
	if err != nil || seen.URL.Path != "/programs/draft" {
		t.Fatalf("err %v, path %s", err, seen.URL.Path)
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Fatalf("mismatch (-want +got):\n%s", diff)
	}
	down, _ := serveJSON(t, http.StatusServiceUnavailable, gen.Error{Code: "llm_unavailable"})
	if _, err := down.DraftProgram(context.Background(), gen.ProgramDraftRequest{}); !errors.Is(err, ErrUnexpectedStatus) {
		t.Fatalf("err = %v", err)
	}
}

func TestProgramCallsFailWithoutAServer(t *testing.T) {
	api, err := NewAPI(http.DefaultClient, "http://127.0.0.1:1", "t")
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := api.CreateProgram(context.Background(), "s", "q"); err == nil {
		t.Fatal("create worked")
	}
	if _, err := api.FetchProgram(context.Background(), "x", nil); err == nil {
		t.Fatal("fetch worked")
	}
	if _, err := api.DraftProgram(context.Background(), gen.ProgramDraftRequest{}); err == nil {
		t.Fatal("draft worked")
	}
}
