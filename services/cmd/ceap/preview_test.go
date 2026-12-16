package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

const wantPreview = `program catalog-fill v3, dry run on online_retail v1 (4,000 rows), run day 2026-12-09
gaps found                 61 gaps, 61 stock_code values
after eligibility          50 gaps, 50 stock_code values (not eligible: 11 exclude:discontinued)
chosen action
  auto_fill (>= 0.90)      50
  ask catalog_owner        0, capped at 20 a day by asks_per_owner_per_day, 0 days
  none                     0
note                       50 proposals are executor_missing
holdout (10%)              5 stock_code values, an estimate, no action
estimated cost             $0.04 compute, 0 paid API calls
sample
  0a1b2c3d4e5f6071 85123A description auto_fill
  0b00000000000000 22001 description not eligible
`

func buildRun(status string) gen.Run {
	proposed := "auto_fill"
	run := gen.Run{RunId: "R1", ProgramId: "catalog-fill", ProgramVersion: 3, DatasetVersion: 1, Mode: "dry_run", Status: gen.RunStatus(status), RunDay: "2026-12-09"}
	if status != "succeeded" {
		return run
	}
	run.Preview = &gen.Preview{
		DatasetRows: 4000, GapsFound: 61, Subjects: 61, EligibleGaps: 50, EligibleSubjects: 50, HoldoutEstimate: 5,
		NotEligible: map[string]int{"exclude:discontinued": 11, "cooldown": 0},
		Proposed:    map[string]int{"auto_fill": 50, "ask": 0, "none": 0}, Notes: map[string]int{"executor_missing": 50},
		Budget: []gen.BudgetUse{{Key: "asks_per_owner_per_day", Cap: 20}},
		Cost:   gen.PreviewCost{Usd: 0.04},
		Sample: []gen.SampleGap{
			{GapId: "0a1b2c3d4e5f6071", Subject: "85123A", Field: "description", Eligible: true, Proposed: &proposed},
			{GapId: "0b00000000000000", Subject: "22001", Field: "description"},
		},
	}
	return run
}

func servePreview(t *testing.T, runs []gen.Run) (api *client.API, calls *[]string) {
	t.Helper()
	spec, _ := fs.ReadFile(app.OpenTemplates(apps.Catalog), "catalog-fill/program.yaml")
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodPost:
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(gen.RunAccepted{RunId: "R1", Status: "running"})
		case strings.HasPrefix(r.URL.Path, "/runs/"):
			next := runs[0]
			if len(runs) > 1 {
				runs = runs[1:]
			}
			_ = json.NewEncoder(w).Encode(next)
		default:
			_ = json.NewEncoder(w).Encode(gen.ProgramVersion{Id: "catalog-fill", Version: 3, SpecYaml: string(spec), DatasetId: "online_retail"})
		}
	}))
	t.Cleanup(srv.Close)
	api, err := client.NewAPI(srv.Client(), srv.URL, "token")
	if err != nil {
		t.Fatal(err)
	}
	return api, &seen
}

func TestPreviewWaitsAndPrintsTheTextBlock(t *testing.T) {
	api, seen := servePreview(t, []gen.Run{buildRun("running"), buildRun("succeeded")})
	var waits []time.Duration
	sleep := func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	var stdout, stderr bytes.Buffer
	if code := previewProgram(context.Background(), api, "catalog-fill", "2026-12-09", sleep, &stdout, &stderr); code != 0 {
		t.Fatalf("code %d: %s", code, stderr.String())
	}
	if diff := cmp.Diff(wantPreview, stdout.String()); diff != "" {
		t.Fatalf("output (-want +got):\n%s", diff)
	}
	if diff := cmp.Diff([]time.Duration{5 * time.Second, 5 * time.Second}, waits); diff != "" {
		t.Fatalf("waits (-want +got):\n%s", diff)
	}
	wantCalls := []string{"POST /programs/catalog-fill/preview", "GET /runs/R1", "GET /runs/R1", "GET /programs/catalog-fill?version=3"}
	if diff := cmp.Diff(wantCalls, *seen); diff != "" {
		t.Fatalf("calls (-want +got):\n%s", diff)
	}
}

func TestPreviewReportsAFailedRun(t *testing.T) {
	failed := buildRun("failed")
	failed.Error = &gen.RunError{Code: "too_many_gaps", Message: "more than 100000 eligible gaps"}
	ended := buildRun("rejected")
	sleep := func(context.Context, time.Duration) error { return nil }
	for _, tc := range []struct {
		run  gen.Run
		want string
	}{{failed, "too_many_gaps: more than 100000 eligible gaps"}, {ended, "without a preview"}} {
		api, _ := servePreview(t, []gen.Run{tc.run})
		var stdout, stderr bytes.Buffer
		if code := previewProgram(context.Background(), api, "catalog-fill", "", sleep, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), tc.want) {
			t.Fatalf("code %d, stderr %q", code, stderr.String())
		}
	}
}

func TestPreviewStopsWhenTheWaitIsCancelled(t *testing.T) {
	api, _ := servePreview(t, []gen.Run{buildRun("running")})
	sleep := func(context.Context, time.Duration) error { return context.Canceled }
	var stdout, stderr bytes.Buffer
	if code := previewProgram(context.Background(), api, "catalog-fill", "", sleep, &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "canceled") {
		t.Fatalf("code %d, stderr %q", code, stderr.String())
	}
}

func TestFormatCount(t *testing.T) {
	for n, want := range map[int]string{0: "0", 999: "999", 1000: "1,000", 1067371: "1,067,371", -4382: "-4,382"} {
		if got := formatCount(n); got != want {
			t.Fatalf("formatCount(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestDescribeCostAddsOnlineScoring(t *testing.T) {
	c := gen.PreviewCost{Usd: 0.04, Online: &gen.OnlineCost{ScoresPerMonth: 1000000, UsdPerMonth: 1.08}}
	if got := describeCost(c); got != "$0.04 compute, 0 paid API calls; online scoring about $1.08 a month for 1,000,000 new records" {
		t.Fatal(got)
	}
}
