package api

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
)

type cannedQueries struct{ err error }

func (c cannedQueries) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	switch {
	case c.err != nil:
		return nil, c.err
	case strings.Contains(sql, "bool_or"):
		return []readout.Row{{"treated", "1820", "528", "true"}, {"holdout", "201", "7", "true"}}, nil
	case strings.Contains(sql, "SELECT kind"):
		return []readout.Row{{"ask", "1640", "528"}}, nil
	case strings.Contains(sql, "DISTINCT"):
		return []readout.Row{{"treated", "1820"}, {"holdout", "201"}}, nil
	}
	return []readout.Row{{"1640", "180"}}, nil
}

type cannedExtras struct{ err error }

func (c cannedExtras) ReadExtras(context.Context, string, int) (readout.Extras, error) {
	auc := 0.68
	return readout.Extras{OrganicFactor: 0.1, ReplayAUC: &auc}, c.err
}

func readoutDeps(t *testing.T, q cannedQueries, x cannedExtras) Deps {
	t.Helper()
	spec, _ := fs.ReadFile(app.OpenTemplates(apps.Catalog), "review-request/program.yaml")
	sql, _ := fs.ReadFile(app.OpenTemplates(apps.Catalog), "review-request/gaps.sql")
	st := &memPrograms{versions: []program.Version{{ID: "review-request", Version: 1, SpecYAML: string(spec), GapsSQL: string(sql)}}}
	return Deps{Programs: st, Readouts: ReadoutDeps{Queries: q, Extras: x}}
}

func TestGetProgramReadoutReturnsArmsAndUplift(t *testing.T) {
	code, body := serve(t, readoutDeps(t, cannedQueries{}, cannedExtras{}), http.MethodGet, "/programs/review-request/readout?from=2026-11-11&to=2026-12-08", "")
	if code != http.StatusOK || body["status"] != "ok" || body["replayAuc"] != 0.68 || body["autofill"] != nil {
		t.Fatalf("code %d body %v", code, body)
	}
	uplift := body["uplift"].(map[string]any)
	if uplift["abs"] != 0.255 || body["window"].(map[string]any)["from"] != "2026-11-11" {
		t.Fatalf("body %v", body)
	}
}

func TestGetProgramReadoutErrors(t *testing.T) {
	cases := []struct {
		name, path, code string
		deps             Deps
		status           int
	}{
		{"unknown program", "/programs/nope-1/readout", "program_not_found", Deps{Programs: &memPrograms{}}, http.StatusNotFound},
		{"bad window", "/programs/review-request/readout?from=2026-12-09&to=2026-12-01", "invalid_request", readoutDeps(t, cannedQueries{}, cannedExtras{}), http.StatusBadRequest},
		{"slow query", "/programs/review-request/readout", "readout_pending", readoutDeps(t, cannedQueries{err: readout.ErrPending}, cannedExtras{}), http.StatusServiceUnavailable},
		{"extras fail", "/programs/review-request/readout", "internal", readoutDeps(t, cannedQueries{}, cannedExtras{err: errors.New("boom")}), http.StatusInternalServerError},
		{"query fails", "/programs/review-request/readout", "internal", readoutDeps(t, cannedQueries{err: readout.ErrQueryFailed}, cannedExtras{}), http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			code, body := serve(t, tc.deps, http.MethodGet, tc.path, "")
			if code != tc.status || body["code"] != tc.code {
				t.Fatalf("code %d body %v", code, body)
			}
		})
	}
}

func TestGetProgramReadoutAsksToRetryWhenPending(t *testing.T) {
	deps := readoutDeps(t, cannedQueries{err: readout.ErrPending}, cannedExtras{})
	deps.Now = func() time.Time { return fixedNow }
	rec := httptest.NewRecorder()
	newTestHandler(config.Config{Stage: "dev"}, deps).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/programs/review-request/readout", http.NoBody))
	if rec.Code != http.StatusServiceUnavailable || rec.Header().Get("Retry-After") != "10" {
		t.Fatalf("code %d headers %v", rec.Code, rec.Header())
	}
}

type rateCounts map[string]store.ActionCounts

func (r rateCounts) CountRunActions(_ context.Context, runID string) (store.ActionCounts, error) {
	return r[runID], nil
}

func TestGetProgramReadoutCountsActionsOverTheRateLimit(t *testing.T) {
	deps := readoutDeps(t, cannedQueries{}, cannedExtras{})
	deps.Catalog = &fakeCatalog{runs: map[string][]store.Run{"review-request": {
		{RunID: "r1", Mode: store.ModeLive, RunDay: "2026-12-01"},
		{RunID: "r2", Mode: store.ModeLive, RunDay: "2026-12-02"},
		{RunID: "r3", Mode: store.ModeDryRun, RunDay: "2026-12-02"},
		{RunID: "r4", Mode: store.ModeLive, RunDay: "2026-10-01"},
	}}}
	deps.Counts = rateCounts{"r1": {RateLimited: 2}, "r2": {RateLimited: 3}, "r3": {RateLimited: 50}, "r4": {RateLimited: 70}}
	code, body := serve(t, deps, http.MethodGet, "/programs/review-request/readout?from=2026-11-11&to=2026-12-08", "")
	if code != http.StatusOK || body["overRateLimit"] != float64(5) {
		t.Fatalf("code %d over %v", code, body["overRateLimit"])
	}
	deps.Catalog = &fakeCatalog{runsErr: errCatalog}
	if code, _ := serve(t, deps, http.MethodGet, "/programs/review-request/readout?from=2026-11-11&to=2026-12-08", ""); code != http.StatusInternalServerError {
		t.Fatalf("catalog error: %d", code)
	}
}
