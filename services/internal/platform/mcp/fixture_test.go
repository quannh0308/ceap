package mcp

import (
	"context"
	"github.com/quannh0308/ceap/services/internal/models/candidate"
	"io/fs"
	"strings"
	"time"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/gap"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
	"github.com/quannh0308/ceap/services/internal/prove/readout"
	"github.com/quannh0308/ceap/services/internal/understand/check"
)

const fixtureRunID = "01JF3Q8M6Y4K2T9W0B5N7C1D2E"

type fixture struct {
	orderID, email string
	dataset        dataset.Dataset
	program        program.Version
	runs           map[string]store.Run
	catalog        app.Catalog
}

type fixtureDatasets struct{ f *fixture }

func (d fixtureDatasets) GetLatestDataset(context.Context, string) (dataset.Dataset, error) {
	return d.f.dataset, nil
}

func (d fixtureDatasets) GetDatasetVersion(context.Context, string, int) (dataset.Dataset, error) {
	return d.f.dataset, nil
}

func (d fixtureDatasets) ListDatasetVersions(context.Context, string) ([]dataset.Dataset, error) {
	return []dataset.Dataset{d.f.dataset}, nil
}

func (fixtureDatasets) PutDatasetVersion(context.Context, dataset.Dataset) error { return nil }

func (fixtureDatasets) PutSchema(context.Context, string, int, dataset.Schema) error { return nil }

func (d fixtureDatasets) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	planted := func(v string) dataset.ColumnProfile {
		return dataset.ColumnProfile{Type: "string", Min: &v, Max: &v, TopValues: []dataset.TopValue{{Value: v, Count: 1}}}
	}
	cols := []dataset.ColumnProfile{planted(d.f.orderID), planted(d.f.email), planted("delivered"), planted("5"), planted("2026-12-01")}
	for i, name := range []string{"order_id", "customer_email", "order_status", "review_score", "order_delivered_customer_date"} {
		cols[i].Name = name
	}
	return cols, nil
}

type fixturePrograms struct{ f *fixture }

func (p fixturePrograms) GetLatestProgram(context.Context, string) (program.Version, error) {
	return p.f.program, nil
}

func (p fixturePrograms) GetProgramVersion(context.Context, string, int) (program.Version, error) {
	return p.f.program, nil
}

func (fixturePrograms) PutProgramVersion(context.Context, program.Version) error { return nil }

type fixtureRuns struct{ f *fixture }

func (r fixtureRuns) ClaimRun(_ context.Context, run store.Run) error {
	r.f.runs[run.RunID] = run
	return nil
}

func (r fixtureRuns) GetRun(_ context.Context, id string) (store.Run, error) {
	run, ok := r.f.runs[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	return run, nil
}

func (fixtureRuns) FindApproval(context.Context, string, int) (store.Run, bool, error) {
	return store.Run{}, false, nil
}

func (fixtureRuns) ApproveRun(context.Context, string, string, string, time.Time) (store.Run, error) {
	return store.Run{}, nil
}

func (fixtureRuns) RejectRun(context.Context, string, string, string, time.Time) (store.Run, error) {
	return store.Run{}, nil
}

func (fixtureRuns) UpdateRunStatus(context.Context, string, string, *chooser.Preview, string, string) error {
	return nil
}

type fixtureQueries struct{ f *fixture }

func (q fixtureQueries) RunQuery(_ context.Context, sql string, _ []string) ([]readout.Row, error) {
	switch {
	case strings.Contains(sql, "FROM gaps g"):
		return []readout.Row{{"0a1b", q.f.orderID, "review_score", "true", "ask", "treated", "executed"}}, nil
	case strings.Contains(sql, "bool_or"):
		return []readout.Row{{"treated", "1820", "528", "false"}, {"holdout", "201", "7", "false"}}, nil
	case strings.Contains(sql, "SELECT kind"):
		return []readout.Row{{"ask", "1640", "528"}}, nil
	case strings.Contains(sql, "DISTINCT"):
		return []readout.Row{{"treated", "1820"}, {"holdout", "201"}}, nil
	}
	return []readout.Row{{"1640", "180"}}, nil
}

type fixtureExtras struct{}

func (fixtureExtras) ReadExtras(context.Context, string, int) (readout.Extras, error) {
	return readout.Extras{}, nil
}

type fixtureActions struct{ f *fixture }

func (a fixtureActions) GetAction(_ context.Context, runID, actionID string) (store.Action, error) {
	if actionID != "a1" {
		return store.Action{}, store.ErrActionNotFound
	}
	return store.Action{RunID: runID, ActionID: actionID, ProgramID: "review-request", Kind: "ask", Status: store.StatusExecuted,
		Subject: a.f.orderID, Field: "customer_email", PersonKey: a.f.email}, nil
}

func (a fixtureActions) GetResult(context.Context, string, string) (store.Result, bool, error) {
	return store.Result{Kind: "ask", Source: "person", Answer: a.f.email, CapturedAt: time.Date(2026, 12, 9, 11, 0, 0, 0, time.UTC)}, true, nil
}

type nopStarter struct{}

func (nopStarter) StartRun(context.Context, gap.RunInput) error { return nil }

func (nopStarter) Publish(context.Context, string, any) error { return nil }

func newFixture(t failer, orderID, email string) *fixture {
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "review-request/program.yaml")
	if err != nil {
		t.Fatalf("%v", err)
	}
	sql, _ := fs.ReadFile(app.OpenTemplates(apps.Catalog), "review-request/gaps.sql")
	catalog, err := app.LoadCatalog(apps.Catalog)
	if err != nil {
		t.Fatalf("%v", err)
	}
	return &fixture{
		catalog: catalog,
		orderID: orderID, email: email,
		dataset: dataset.Dataset{ID: "olist_orders", Version: 1, Status: dataset.StatusReady, RowCount: 4, ColumnCount: 5,
			CreatedAt: time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC), Schema: dataset.Schema{Status: dataset.SchemaConfirmed,
				EntityKey: []string{"order_id"}, PIIColumns: []string{"order_id", "customer_email"}}},
		program: program.Version{ID: "review-request", Version: 1, DatasetID: "olist_orders", SpecYAML: string(spec), GapsSQL: string(sql)},
		runs: map[string]store.Run{fixtureRunID: {RunID: fixtureRunID, ProgramID: "review-request", Mode: store.ModeDryRun,
			Status: "succeeded", RunDay: "2026-12-09", ProgramVersion: 1, DatasetVersion: 1}},
	}
}

type fixtureInstalls struct{}

func (fixtureInstalls) RecordAppVersion(context.Context, store.AppVersion) (int, error) {
	return 1, nil
}

func (fixtureInstalls) PutInstall(context.Context, store.Install) error { return nil }

func (fixtureInstalls) DeleteInstall(context.Context, string) error { return nil }

func (fixtureInstalls) DisableInstall(context.Context, store.Install) error { return nil }

func (fixtureInstalls) SetInstallConfig(context.Context, string, map[string]string, []string) error {
	return nil
}

func (fixtureInstalls) ListInstalls(context.Context) ([]store.Install, error) {
	at := time.Date(2026, 12, 9, 9, 0, 0, 0, time.UTC)
	return []store.Install{{AppID: "review-request", Registry: 1, Version: "1.0.0", InstalledBy: "sub-mia", InstalledAt: at}}, nil
}

type fixtureFindings struct{}

func (fixtureFindings) ListFindings(context.Context, string, int) ([]check.Finding, error) {
	return []check.Finding{
		{CheckID: "not_empty:review_score", Kind: "not_empty", Column: "review_score", Source: check.SourceBuiltIn, Failing: 2, Rows: 10, Share: 0.2, Examples: []map[string]string{}},
		{CheckID: "not_empty:order_id", Kind: "not_empty", Column: "order_id", Failing: 0, Rows: 10},
	}, nil
}

func newFixtureServer(f *fixture) *api.Server {
	ds := fixtureDatasets{f: f}
	return api.NewServer(config.Config{Stage: "dev", Version: "test"}, api.Deps{
		Apps: f.catalog, AppRegistry: fixtureInstalls{}, Findings: fixtureFindings{},
		Datasets: ds, Profiles: ds, Programs: fixturePrograms{f: f}, Templates: app.OpenTemplates(apps.Catalog),
		DatasetVersions: ds, Runs: fixtureRuns{f: f}, Starter: nopStarter{}, Events: nopStarter{},
		NewID:         func() string { return "01JF3Q8M6Y4K2T9W0B5N7C1D3F" },
		Readouts:      api.ReadoutDeps{Queries: fixtureQueries{f: f}, Extras: fixtureExtras{}},
		ActionDetails: fixtureActions{f: f},
		Candidates:    fixtureCandidates{},
		Now:           func() time.Time { return time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC) },
	})
}

type fixtureCandidates struct{}

func (fixtureCandidates) ReadBoard(context.Context, string) (candidate.Board, error) {
	c := candidate.Candidate{Program: "review-request", Kind: candidate.KindModel, ID: "response-propensity@1", Status: candidate.StatusChampion,
		Reason: "gain at budget over the champion 0.15 >= 0.01", EvalSet: "review-request/response-propensity/time-split",
		Scorecard: candidate.Scorecard{Metric: candidate.MetricGainAtBudget, Value: 0.15, Rows: 20}}
	return candidate.Board{Candidates: []candidate.Candidate{c}, Champions: map[string]string{candidate.KindModel: c.ID}}, nil
}
