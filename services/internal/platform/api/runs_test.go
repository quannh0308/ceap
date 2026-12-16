package api

import (
	"context"
	"net/http"
	"pgregory.net/rapid"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const testRunID = "01JF3Q8M6Y4K2T9W0B5N7C1D2E"

type memRuns struct {
	runs     map[string]store.Run
	running  bool
	approved bool
}

func (m *memRuns) ClaimRun(_ context.Context, r store.Run) error {
	if m.running {
		return &store.ActiveRunError{RunID: "01JF3Q8M6Y4K2T9W0B5N7C1D2X"}
	}
	m.runs[r.RunID] = r
	return nil
}

func (m *memRuns) FindApproval(context.Context, string, int) (store.Run, bool, error) {
	return store.Run{ApprovedBy: "user-sub", ApprovedAt: fixedNow}, m.approved, nil
}

func (m *memRuns) RejectRun(_ context.Context, id, _, _ string, at time.Time) (store.Run, error) {
	r, ok := m.runs[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	if r.Status != store.StatusAwaitingApproval {
		return store.Run{}, store.ErrNotAwaitingApproval
	}
	r.Status, r.FinishedAt = store.StatusRejected, at
	m.runs[id] = r
	return r, nil
}

func (m *memRuns) ApproveRun(_ context.Context, id, by, via string, at time.Time) (store.Run, error) {
	r, ok := m.runs[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	if r.Status != store.StatusAwaitingApproval {
		return store.Run{}, store.ErrNotAwaitingApproval
	}
	r.Status, r.ApprovedBy, r.ApprovedVia, r.ApprovedAt = store.StatusRunning, by, via, at
	m.runs[id] = r
	return r, nil
}

func (m *memRuns) GetRun(_ context.Context, id string) (store.Run, error) {
	r, ok := m.runs[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	return r, nil
}

func (m *memRuns) UpdateRunStatus(context.Context, string, string, *chooser.Preview, string, string) error {
	return nil
}

type listedVersions []dataset.Dataset

func (l listedVersions) ListDatasetVersions(context.Context, string) ([]dataset.Dataset, error) {
	return l, nil
}

type recordingStarter struct{ runs []gap.RunInput }

func (r *recordingStarter) StartRun(_ context.Context, in gap.RunInput) error {
	r.runs = append(r.runs, in)
	return nil
}

type recordingEvents struct{ types []string }

func (r *recordingEvents) Publish(_ context.Context, detailType string, _ any) error {
	r.types = append(r.types, detailType)
	return nil
}

func runDeps(runs *memRuns, starter *recordingStarter, events *recordingEvents) Deps {
	confirmed := dataset.Dataset{
		ID: "online_retail", Version: 1, Status: dataset.StatusReady, RowCount: 4000,
		CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Schema: dataset.Schema{Status: dataset.SchemaConfirmed},
	}
	programs := &memPrograms{versions: []program.Version{{ID: "catalog-fill", Version: 1, DatasetID: "online_retail"}}}
	return Deps{
		Programs: programs, DatasetVersions: listedVersions{confirmed}, Runs: runs, Starter: starter, Events: events,
		NewID:  func() string { return testRunID },
		Ask:    ask.ConnectDeps{Configs: &memExecutors{stored: map[string]store.ExecutorConfig{}}},
		Counts: fixedCounts{counts: store.ActionCounts{Allowed: 3, Deferred: 2, Executed: 7, Failed: 1, Answered: 4, RateLimited: 2}},
	}
}

type fixedCounts struct {
	counts store.ActionCounts
	err    error
}

func (f fixedCounts) CountRunActions(context.Context, string) (store.ActionCounts, error) {
	return f.counts, f.err
}

func TestPostProgramPreviewStartsADryRun(t *testing.T) {
	runs, starter, events := &memRuns{runs: map[string]store.Run{}}, &recordingStarter{}, &recordingEvents{}
	code, body := serve(t, runDeps(runs, starter, events), http.MethodPost, "/programs/catalog-fill/preview", `{"runDay":"2026-12-09"}`)
	if code != http.StatusAccepted {
		t.Fatalf("status %d: %v", code, body)
	}
	if diff := cmp.Diff(map[string]any{"runId": testRunID, "status": "running"}, body); diff != "" {
		t.Fatalf("body (-want +got):\n%s", diff)
	}
	want := gap.RunInput{RunID: testRunID, ProgramID: "catalog-fill", ProgramVersion: 1, DatasetVersion: 1, DatasetRows: 4000, RunDay: "2026-12-09", Mode: "dry_run", Joins: []store.DatasetRead{}}
	if diff := cmp.Diff([]gap.RunInput{want}, starter.runs); diff != "" || len(events.types) != 1 {
		t.Fatalf("started (-want +got):\n%s events %v", diff, events.types)
	}
	code, _ = serve(t, runDeps(runs, starter, events), http.MethodPost, "/programs/catalog-fill/preview", "")
	if code != http.StatusAccepted || starter.runs[1].RunDay != "2026-12-10" {
		t.Fatalf("no body: status %d, day %s", code, starter.runs[1].RunDay)
	}
}

func TestPostProgramPreviewErrors(t *testing.T) {
	cases := []struct {
		name, path, body string
		running          bool
		status           int
		code             string
	}{
		{"unknown program version", "/programs/catalog-fill/preview", `{"version":4}`, false, http.StatusNotFound, "program_not_found"},
		{"already running", "/programs/catalog-fill/preview", `{}`, true, http.StatusConflict, "run_in_progress"},
		{"bad run day", "/programs/catalog-fill/preview", `{"runDay":"2026-02-30"}`, false, http.StatusBadRequest, "invalid_request"},
		{"too early for the data", "/programs/catalog-fill/preview", `{"runDay":"2026-11-30"}`, false, http.StatusConflict, "schema_not_confirmed"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			runs := &memRuns{runs: map[string]store.Run{}, running: tc.running}
			code, body := serve(t, runDeps(runs, &recordingStarter{}, &recordingEvents{}), http.MethodPost, tc.path, tc.body)
			if code != tc.status || body["code"] != tc.code {
				t.Fatalf("status %d body %v", code, body)
			}
			if tc.running {
				want := []any{map[string]any{"runId": "01JF3Q8M6Y4K2T9W0B5N7C1D2X"}}
				if diff := cmp.Diff(want, body["details"]); diff != "" {
					t.Fatalf("details (-want +got):\n%s", diff)
				}
			}
		})
	}
}

func finishedRun() store.Run {
	return store.Run{
		RunID: testRunID, ProgramID: "catalog-fill", Mode: "dry_run", Status: "succeeded", RunDay: "2026-12-09",
		ProgramVersion: 3, DatasetVersion: 1, StartedAt: time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC),
		FinishedAt: time.Date(2026, 12, 9, 10, 3, 12, 0, time.UTC),
		Preview: &chooser.Preview{
			DatasetRows: 4000, GapsFound: 61, Subjects: 61, EligibleGaps: 50, EligibleSubjects: 50, HoldoutEstimate: 5,
			NotEligible: map[string]int{"exclude:discontinued": 11, "cooldown": 0},
			Proposed:    map[string]int{"auto_fill": 50, "ask": 0, "none": 0}, Notes: map[string]int{"executor_missing": 50},
			Budget: []chooser.BudgetUse{{Key: "asks_per_owner_per_day", Cap: 20}},
			Cost:   chooser.PreviewCost{USD: 0.04, Cost: chooser.Cost{GlueDPUSeconds: 240, AthenaBytes: 10485760}},
			Sample: []chooser.SampleGap{{GapID: "0a1b2c3d4e5f6071", Subject: "85123A", Field: "description", Eligible: true, Proposed: "auto_fill", Value: "WHITE HANGING HEART"}, {GapID: "0b", Subject: "x", Field: "description"}},
		},
	}
}

func TestGetRunReturnsThePreview(t *testing.T) {
	runs := &memRuns{runs: map[string]store.Run{testRunID: finishedRun()}}
	code, body := serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/"+testRunID, "")
	if code != http.StatusOK {
		t.Fatalf("status %d: %v", code, body)
	}
	preview := body["preview"].(map[string]any)
	if body["finishedAt"] != "2026-12-09T10:03:12Z" || body["error"] != nil || preview["gapsFound"] != 61.0 {
		t.Fatalf("body %v", body)
	}
	cost := map[string]any{"usd": 0.04, "glueDpuSeconds": 240.0, "athenaBytes": 10485760.0, "paidApiCalls": 0.0}
	if diff := cmp.Diff(cost, preview["cost"]); diff != "" {
		t.Fatalf("cost (-want +got):\n%s", diff)
	}
	sample := preview["sample"].([]any)
	first, second := sample[0].(map[string]any), sample[1].(map[string]any)
	if first["proposed"] != "auto_fill" || first["value"] != "WHITE HANGING HEART" || second["proposed"] != nil || second["question"] != nil {
		t.Fatalf("sample %v", sample)
	}
	if preview["holdout"] != 0.0 {
		t.Fatalf("holdout %v", preview["holdout"])
	}
	budget := []any{map[string]any{"key": "asks_per_owner_per_day", "proposed": 0.0, "cap": 20.0, "daysNeeded": 0.0}}
	if diff := cmp.Diff(budget, preview["budget"]); diff != "" {
		t.Fatalf("budget (-want +got):\n%s", diff)
	}
}

func TestGetRunShowsARunningOrFailedRun(t *testing.T) {
	failed := finishedRun()
	failed.Status, failed.Preview, failed.ErrorCode, failed.ErrorMessage = "failed", nil, "too_many_gaps", "too many"
	running := finishedRun()
	running.RunID, running.Status, running.Preview, running.FinishedAt = "R2", "running", nil, time.Time{}
	runs := &memRuns{runs: map[string]store.Run{testRunID: failed, "R2": running}}
	_, body := serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/"+testRunID, "")
	if diff := cmp.Diff(map[string]any{"code": "too_many_gaps", "message": "too many"}, body["error"]); diff != "" || body["preview"] != nil {
		t.Fatalf("error (-want +got):\n%s", diff)
	}
	_, body = serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/R2", "")
	if _, ok := body["finishedAt"]; ok || body["status"] != "running" {
		t.Fatalf("body %v", body)
	}
	code, body := serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/nope", "")
	if code != http.StatusNotFound || body["code"] != "run_not_found" {
		t.Fatalf("status %d body %v", code, body)
	}
}

func TestGetRunReturnsTheAutofillSection(t *testing.T) {
	r := finishedRun()
	r.Preview.Autofill = &chooser.AutofillSummary{
		MinConfidence: 0.9, MeanConfidence: 0.962, FellThrough: 6, Fills: map[string]int{"description": 44},
		Masked: []chooser.MaskedCheck{{Field: "description", Masked: 1000, Filled: 961, Correct: 948, Accuracy: 0.9865, Coverage: 0.961}},
	}
	runs := &memRuns{runs: map[string]store.Run{testRunID: r}}
	_, body := serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/"+testRunID, "")
	want := map[string]any{
		"minConfidence": 0.9, "meanConfidence": 0.962, "fellThrough": 6.0, "fills": map[string]any{"description": 44.0},
		"masked": []any{map[string]any{
			"field": "description", "masked": 1000.0, "filled": 961.0, "correct": 948.0, "accuracy": 0.9865,
			"coverage": 0.961, "smallSample": false, "blockedLowAccuracy": false,
		}},
	}
	if diff := cmp.Diff(want, body["autofill"]); diff != "" {
		t.Fatalf("autofill (-want +got):\n%s", diff)
	}
	r.Preview.Autofill = &chooser.AutofillSummary{MinConfidence: 0.9}
	runs.runs[testRunID] = r
	_, body = serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/"+testRunID, "")
	if af := body["autofill"].(map[string]any); af["fills"] == nil || len(af["masked"].([]any)) != 0 {
		t.Fatalf("empty autofill %v", af)
	}
	r.Preview = nil
	runs.runs[testRunID] = r
	if _, body = serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/"+testRunID, ""); body["autofill"] != nil {
		t.Fatalf("a run without a preview has no autofill: %v", body["autofill"])
	}
}

func TestCountHeldOutMakesTheFunnelAddUp(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		proposed := rapid.MapOf(rapid.SampledFrom([]string{"ask", "auto_fill", "none"}), rapid.IntRange(0, 5000)).Draw(rt, "proposed")
		held := rapid.IntRange(0, 5000).Draw(rt, "held")
		acted := 0
		for _, n := range proposed {
			acted += n
		}
		p := convertPreview(&chooser.Preview{EligibleGaps: acted + held, Proposed: proposed})
		if p.Holdout != held {
			rt.Fatalf("holdout %d, want %d", p.Holdout, held)
		}
	})
}

func TestGetRunReturnsTheEnrichSectionAndTheModelCost(t *testing.T) {
	r := finishedRun()
	r.Preview.Cost.ModelUSD = 0.0042
	r.Preview.Enrich = &chooser.EnrichSummary{
		MinConfidence: 0.8, CostPerCallUSD: 0.0002, CapUSD: 2, Calls: 21, Fills: 19, NoFill: map[string]int{"ungrounded": 2},
		SpentUSD: 0.0042, EstimatedUSD: 0.0114, Masked: []chooser.MaskedCheck{{Field: "description", Masked: 20, Filled: 19, Correct: 18, Accuracy: 0.947}},
	}
	runs := &memRuns{runs: map[string]store.Run{testRunID: r}}
	_, body := serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/"+testRunID, "")
	e := body["enrich"].(map[string]any)
	if e["calls"] != 21.0 || e["estimatedUsd"] != 0.0114 || e["noFill"].(map[string]any)["ungrounded"] != 2.0 || len(e["masked"].([]any)) != 1 {
		t.Fatalf("enrich %v", e)
	}
	cost := body["preview"].(map[string]any)["cost"].(map[string]any)
	if cost["modelUsd"] != 0.0042 {
		t.Fatalf("cost %v", cost)
	}
	r.Preview.Enrich, r.Preview.Cost.ModelUSD = &chooser.EnrichSummary{}, 0
	runs.runs[testRunID] = r
	_, body = serve(t, runDeps(runs, nil, nil), http.MethodGet, "/runs/"+testRunID, "")
	if e := body["enrich"].(map[string]any); e["noFill"] == nil || body["preview"].(map[string]any)["cost"].(map[string]any)["modelUsd"] != nil {
		t.Fatalf("empty enrich %v", body)
	}
}

func TestConvertPreviewCarriesTheOnlineCost(t *testing.T) {
	p := convertPreview(&chooser.Preview{Cost: chooser.PreviewCost{Online: &chooser.OnlineCost{ScoresPerMonth: 100, USDPerMonth: 0.5}}})
	if p.Cost.Online == nil || p.Cost.Online.ScoresPerMonth != 100 || p.Cost.Online.UsdPerMonth != 0.5 {
		t.Fatalf("online %+v", p.Cost.Online)
	}
	if convertPreview(&chooser.Preview{}).Cost.Online != nil {
		t.Fatal("batch program has no online cost")
	}
}

func TestConvertCountsAddsReceiptsOnlyWhenThereAreAny(t *testing.T) {
	if got := convertCounts(nil, store.ActionCounts{Executed: 3}); got.Receipts != nil {
		t.Fatalf("receipts %+v, want none", got.Receipts)
	}
	got := convertCounts(nil, store.ActionCounts{Executed: 3, Receipts: store.ReceiptCounts{Sent: 1, Skipped: 1}})
	if got.Receipts == nil || got.Receipts.Sent != 1 || got.Receipts.Skipped != 1 || got.Receipts.Failed != 0 {
		t.Fatalf("receipts %+v", got.Receipts)
	}
}
