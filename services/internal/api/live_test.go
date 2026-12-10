package api

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/store"
)

func personDeps(runs *memRuns, starter *recordingStarter, person string) Deps {
	deps := runDeps(runs, starter, &recordingEvents{})
	deps.Person = func(context.Context) string { return person }
	return deps
}

func TestPostProgramRunWaitsForApprovalThenStarts(t *testing.T) {
	runs, starter := &memRuns{runs: map[string]store.Run{}}, &recordingStarter{}
	code, body := serve(t, personDeps(runs, starter, "user-sub"), http.MethodPost, "/programs/catalog-fill/runs", `{"version":1,"runDay":"2026-12-09"}`)
	if diff := cmp.Diff(map[string]any{"runId": testRunID, "status": "awaiting_approval"}, body); code != http.StatusCreated || diff != "" {
		t.Fatalf("status %d (-want +got):\n%s", code, diff)
	}
	if len(starter.runs) != 0 || runs.runs[testRunID].Mode != store.ModeLive {
		t.Fatalf("an unapproved run started: %+v", starter.runs)
	}
	code, body = serve(t, personDeps(runs, starter, "user-sub"), http.MethodPost, "/runs/"+testRunID+"/approve", "")
	want := map[string]any{"runId": testRunID, "status": "running", "approvedBy": "user-sub", "approvedAt": "2026-12-10T10:00:00Z"}
	if diff := cmp.Diff(want, body); code != http.StatusOK || diff != "" {
		t.Fatalf("status %d (-want +got):\n%s", code, diff)
	}
	if len(starter.runs) != 1 || starter.runs[0].Mode != store.ModeLive {
		t.Fatalf("starts %+v", starter.runs)
	}
	_, body = serve(t, personDeps(runs, starter, "user-sub"), http.MethodGet, "/runs/"+testRunID, "")
	if body["approvedBy"] != "user-sub" || body["approvedAt"] != "2026-12-10T10:00:00Z" {
		t.Fatalf("run %v", body)
	}
}

func TestPostProgramRunStartsAtOnceWhenTheVersionIsApproved(t *testing.T) {
	runs, starter := &memRuns{runs: map[string]store.Run{}, approved: true}, &recordingStarter{}
	code, body := serve(t, personDeps(runs, starter, ""), http.MethodPost, "/programs/catalog-fill/runs", "")
	if code != http.StatusCreated || body["status"] != "running" || len(starter.runs) != 1 {
		t.Fatalf("status %d body %v starts %d", code, body, len(starter.runs))
	}
	runs.running = true
	code, body = serve(t, personDeps(runs, starter, ""), http.MethodPost, "/programs/catalog-fill/runs", "")
	if code != http.StatusConflict || body["code"] != "run_in_progress" {
		t.Fatalf("status %d body %v", code, body)
	}
}

func TestPostRunApprovalErrors(t *testing.T) {
	waiting := store.Run{RunID: testRunID, ProgramID: "catalog-fill", Mode: store.ModeLive, Status: store.StatusAwaitingApproval}
	done := waiting
	done.RunID, done.Status = "R2", "succeeded"
	cases := []struct {
		name, id, person string
		status           int
		code             string
	}{
		{"a machine token", testRunID, "", http.StatusForbidden, "approval_requires_person"},
		{"a run not waiting", "R2", "user-sub", http.StatusConflict, "not_awaiting_approval"},
		{"an unknown run", "nope", "user-sub", http.StatusNotFound, "run_not_found"},
	}
	for _, c := range cases {
		runs := &memRuns{runs: map[string]store.Run{testRunID: waiting, "R2": done}}
		code, body := serve(t, personDeps(runs, &recordingStarter{}, c.person), http.MethodPost, "/runs/"+c.id+"/approve", "")
		if code != c.status || body["code"] != c.code {
			t.Errorf("%s: status %d body %v", c.name, code, body)
		}
	}
}

func TestPickPerson(t *testing.T) {
	cases := []struct {
		name   string
		claims map[string]string
		want   string
	}{
		{"access token of a person", map[string]string{"token_use": "access", "username": "ana", "sub": "s1"}, "s1"},
		{"id token of a person", map[string]string{"token_use": "id", "cognito:username": "ana", "sub": "s1"}, "s1"},
		{"machine client token", map[string]string{"token_use": "access", "client_id": "c", "sub": "c"}, ""},
		{"other token use", map[string]string{"token_use": "refresh", "username": "ana", "sub": "s1"}, ""},
	}
	for _, c := range cases {
		if got := pickPerson(c.claims); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
	if got := readPersonSubject(context.Background()); got != "" {
		t.Fatalf("no request context: %q", got)
	}
}
