package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func buildAutofill() *gen.AutofillSummary {
	return &gen.AutofillSummary{
		MinConfidence: 0.9, MeanConfidence: 0.962, FellThrough: 6, Fills: map[string]int{"description": 44},
		Masked: []gen.MaskedCheck{{Field: "description", Masked: 1000, Filled: 961, Correct: 948, Accuracy: 0.9865}},
	}
}

func buildLiveRun(status string) gen.Run {
	run := buildRun(status)
	run.Mode = "live"
	if status == "succeeded" {
		run.Autofill = buildAutofill()
	}
	return run
}

type liveServer struct {
	start     gen.RunAccepted
	runs      []gen.Run
	calls     []string
	decisions []string
	failed    bool
}

func (l *liveServer) serve(t *testing.T) *client.API {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		l.calls = append(l.calls, r.Method+" "+r.URL.Path)
		w.Header().Set("Content-Type", "application/json")
		switch {
		case l.failed:
			w.WriteHeader(http.StatusForbidden)
			_ = json.NewEncoder(w).Encode(gen.Error{Code: "approval_requires_person", Message: "only a person", Details: []any{}})
		case strings.HasSuffix(r.URL.Path, "/approve"):
			at := time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)
			var body gen.RunDecision
			_ = json.NewDecoder(r.Body).Decode(&body)
			l.decisions = append(l.decisions, string(*body.Decision))
			_ = json.NewEncoder(w).Encode(gen.RunApproval{RunId: "R1", Status: "running", ApprovedBy: "user-sub", ApprovedAt: at})
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(l.start)
		default:
			next := l.runs[0]
			if len(l.runs) > 1 {
				l.runs = l.runs[1:]
			}
			_ = json.NewEncoder(w).Encode(next)
		}
	}))
	t.Cleanup(srv.Close)
	api, err := client.NewAPI(srv.Client(), srv.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	return api
}

func noWait(context.Context, time.Duration) error { return nil }

const wantLiveSummary = "program catalog-fill v3, live run R1 on run day 2026-12-09, succeeded\nauto_fill (>= 0.90)  44 fills, masked accuracy 0.99\n"

func TestRunPrintsAwaitingApprovalForANewVersion(t *testing.T) {
	l := &liveServer{start: gen.RunAccepted{RunId: "R1", Status: "awaiting_approval"}}
	var stdout, stderr bytes.Buffer
	if code := startLiveRun(context.Background(), l.serve(t), "catalog-fill", 0, "2026-12-09", noWait, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	if stdout.String() != "awaiting_approval R1\n" || !strings.Contains(stderr.String(), "ceap run approve R1") {
		t.Fatalf("stdout %q stderr %q", stdout.String(), stderr.String())
	}
	if diff := cmp.Diff([]string{"POST /programs/catalog-fill/runs"}, l.calls); diff != "" {
		t.Fatalf("calls (-want +got):\n%s", diff)
	}
}

func TestRunWaitsAndPrintsTheSummaryForAnApprovedVersion(t *testing.T) {
	l := &liveServer{start: gen.RunAccepted{RunId: "R1", Status: "running"}, runs: []gen.Run{buildLiveRun("running"), buildLiveRun("succeeded")}}
	var stdout, stderr bytes.Buffer
	if code := startLiveRun(context.Background(), l.serve(t), "catalog-fill", 0, "", noWait, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	if diff := cmp.Diff(wantLiveSummary, stdout.String()); diff != "" {
		t.Fatalf("output (-want +got):\n%s", diff)
	}
}

func TestApproveStartsAndPrintsTheSummary(t *testing.T) {
	l := &liveServer{runs: []gen.Run{buildLiveRun("succeeded")}}
	var stdout, stderr bytes.Buffer
	if code := approveLiveRun(context.Background(), l.serve(t), "R1", decisionApprove, noWait, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	if diff := cmp.Diff(wantLiveSummary, stdout.String()); diff != "" || !strings.Contains(stderr.String(), "approved by user-sub") {
		t.Fatalf("output (-want +got):\n%s\nstderr %s", diff, stderr.String())
	}
	if l.calls[0] != "POST /runs/R1/approve" {
		t.Fatalf("calls %v", l.calls)
	}
}

func TestLiveCommandsReportErrors(t *testing.T) {
	var stdout, stderr bytes.Buffer
	refused := &liveServer{failed: true}
	if code := approveLiveRun(context.Background(), refused.serve(t), "R1", decisionApprove, noWait, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "approval_requires_person") {
		t.Fatalf("code %d stderr %q", code, stderr.String())
	}
	if code := startLiveRun(context.Background(), refused.serve(t), "catalog-fill", 0, "", noWait, &stdout, &stderr); code != 1 {
		t.Fatalf("code %d", code)
	}
	failed := buildLiveRun("failed")
	failed.Error = &gen.RunError{Code: "write_failed", Message: "firehose"}
	broken := &liveServer{start: gen.RunAccepted{RunId: "R1", Status: "running"}, runs: []gen.Run{failed}}
	stderr.Reset()
	if code := startLiveRun(context.Background(), broken.serve(t), "catalog-fill", 0, "", noWait, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "write_failed") {
		t.Fatalf("code %d stderr %q", code, stderr.String())
	}
}

func TestPreviewPrintsTheAutofillLine(t *testing.T) {
	run := buildRun("succeeded")
	run.Autofill = buildAutofill()
	api, _ := servePreview(t, []gen.Run{run})
	var stdout, stderr bytes.Buffer
	if code := previewProgram(context.Background(), api, "catalog-fill", "", noWait, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	if !strings.Contains(stdout.String(), "note                       50 proposals are executor_missing\nauto_fill (>= 0.90)  44 fills, masked accuracy 0.99\n") {
		t.Fatalf("output:\n%s", stdout.String())
	}
}

func TestFormatAutofillWithoutFills(t *testing.T) {
	got := formatAutofill(gen.AutofillSummary{MinConfidence: 0.75})
	if got != "auto_fill (>= 0.75)  0 fills, masked accuracy n/a" {
		t.Fatalf("got %q", got)
	}
}

func TestRunApproveRejectsWithoutWaiting(t *testing.T) {
	l := &liveServer{}
	var stdout, stderr bytes.Buffer
	if code := dispatchRun(context.Background(), l.serve(t), "approve", runFlags{reject: true, args: []string{"R1"}}, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	if stdout.String() != "run R1 rejected by user-sub at 2026-12-09T11:00:00Z\n" || len(l.calls) != 1 || l.decisions[0] != "reject" {
		t.Fatalf("stdout %q calls %v decisions %v", stdout.String(), l.calls, l.decisions)
	}
}

func TestRunStatusPrintsTheCounts(t *testing.T) {
	run := buildLiveRun("succeeded")
	by := "sub-mia"
	run.ApprovedBy = &by
	run.Counts = &gen.RunCounts{Gaps: 1200, None: 3, Allowed: 412, Deferred: 88, Executed: 410, Failed: 2, Answered: 57}
	l := &liveServer{runs: []gen.Run{run}}
	var stdout, stderr bytes.Buffer
	if code := dispatchRun(context.Background(), l.serve(t), "status", runFlags{args: []string{"R1"}}, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	want := "program catalog-fill v3, live run R1 on run day 2026-12-09, succeeded\napproved by sub-mia\n" +
		"gaps 1,200, none 3, allowed 412, deferred 88, executed 410, failed 2, answered 57\n" +
		"auto_fill (>= 0.90)  44 fills, masked accuracy 0.99\n"
	if diff := cmp.Diff(want, stdout.String()); diff != "" {
		t.Fatalf("output (-want +got):\n%s", diff)
	}
	refused := &liveServer{failed: true}
	if code := dispatchRun(context.Background(), refused.serve(t), "status", runFlags{args: []string{"R1"}}, &stdout, &stderr); code != 1 {
		t.Fatalf("code %d", code)
	}
	if code := dispatchRun(context.Background(), l.serve(t), "rerun", runFlags{args: []string{"R1"}}, &stdout, &stderr); code != 2 {
		t.Fatalf("code %d", code)
	}
}

func TestRunStartSendsTheVersion(t *testing.T) {
	l := &liveServer{start: gen.RunAccepted{RunId: "R1", Status: "awaiting_approval"}}
	var stdout, stderr bytes.Buffer
	f := runFlags{version: 3, args: []string{"catalog-fill"}}
	if code := dispatchRun(context.Background(), l.serve(t), "start", f, &stdout, &stderr); code != 0 || stdout.String() != "awaiting_approval R1\n" {
		t.Fatalf("code %d stdout %q", code, stdout.String())
	}
}

func TestParseRunFlags(t *testing.T) {
	f, err := parseRunFlags([]string{"catalog-fill", "--version", "3", "--day", "2026-12-09", "--stage", "dev"})
	if err != nil || f.version != 3 || f.day != "2026-12-09" || f.stage != "dev" || len(f.args) != 1 {
		t.Fatalf("flags %+v, err %v", f, err)
	}
	if f, err := parseRunFlags([]string{"R1", "--reject", "--stage", "dev"}); err != nil || !f.reject {
		t.Fatalf("flags %+v, err %v", f, err)
	}
	if _, err := parseRunFlags([]string{"R1", "--stage", "Bad"}); err == nil {
		t.Fatal("a bad stage must fail")
	}
	if _, err := parseRunFlags([]string{"--nope"}); err == nil {
		t.Fatal("an unknown flag must fail")
	}
	if code := runLive(context.Background(), nil); code != 2 {
		t.Fatalf("code %d", code)
	}
	if code := runLive(context.Background(), []string{"status"}); code != 2 {
		t.Fatalf("code %d", code)
	}
}
