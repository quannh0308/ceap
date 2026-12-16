package enrich

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/appkit/ragenrich"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var (
	errBoom = errors.New("boom")
	testNow = time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
)

type fakeRows struct {
	mu      sync.Mutex
	gaps    [][]string
	masked  [][]string
	docs    [][]string
	queries []string
	err     error
}

func (f *fakeRows) QueryRows(_ context.Context, sql string, _ []string) ([][]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.queries = append(f.queries, sql)
	switch {
	case f.err != nil:
		return nil, f.err
	case strings.Contains(sql, "AS truth"):
		return f.masked, nil
	case strings.Contains(sql, "SELECT DISTINCT"):
		return f.docs, nil
	}
	return f.gaps, nil
}

type fakeProfiles struct{ cols []string }

func (f fakeProfiles) ReadProfile(context.Context, string, int) ([]dataset.ColumnProfile, error) {
	out := make([]dataset.ColumnProfile, len(f.cols))
	for i, c := range f.cols {
		out[i] = dataset.ColumnProfile{Name: c}
	}
	return out, nil
}

type fakeDatasets struct {
	ds  dataset.Dataset
	err error
}

func (f fakeDatasets) GetDatasetVersion(context.Context, string, int) (dataset.Dataset, error) {
	return f.ds, f.err
}

func (f fakeDatasets) GetLatestDataset(context.Context, string) (dataset.Dataset, error) {
	return f.ds, f.err
}

type fakeInstalls struct {
	installs []store.Install
	err      error
}

func (f fakeInstalls) ListInstalls(context.Context) ([]store.Install, error) {
	return f.installs, f.err
}

type fakeSecrets struct{ err error }

func (f fakeSecrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	return []byte("key-" + name), f.err
}

type fakeApp struct {
	mu       sync.Mutex
	fills    map[string]ragenrich.FillResult
	requests []app.ChannelRequest
	badSig   bool
	fail     bool
	reply    string
}

func (f *fakeApp) InvokeApp(_ context.Context, target app.Target, call app.SignedCall) ([]byte, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !app.VerifySignature([]byte("key-ceap/dev/app/rag-enrich/signing-key"), call.Body, call.Signature) || target.Name != "ceap-dev-app-rag-enrich" {
		f.badSig = true
	}
	var req app.ChannelRequest
	_ = json.Unmarshal(call.Body, &req)
	f.requests = append(f.requests, req)
	if f.fail {
		return []byte(`{"contract":1,"status":"failed","result":{"error":"nope"}}`), nil
	}
	if f.reply != "" {
		return []byte(f.reply), nil
	}
	if req.Kind == ragenrich.KindIndex {
		docs, _ := req.Gap["documents"].([]any)
		raw, _ := json.Marshal(ragenrich.IndexResult{Indexed: len(docs), Passages: len(docs), Tokens: 10 * len(docs), CostUSD: 0.0001, EmbeddingModel: "m"})
		return json.Marshal(app.ChannelReply{Contract: 1, Status: app.StatusSent, Result: raw})
	}
	subject, _ := req.Gap["subject"].(string)
	res, ok := f.fills[subject]
	if !ok {
		res = ragenrich.FillResult{NoFill: ragenrich.NoFillNoPassages, CostUSD: 0.00001}
	}
	raw, _ := json.Marshal(res)
	return json.Marshal(app.ChannelReply{Contract: 1, Status: app.StatusFilled, Result: raw})
}

func (f *fakeApp) kinds() map[string]int {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := map[string]int{}
	for _, r := range f.requests {
		out[r.Kind]++
	}
	return out
}

type memSpend struct {
	mu    sync.Mutex
	total float64
	err   error
}

func (m *memSpend) ReadSpend(context.Context, string, time.Time) (float64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.total, m.err
}

func (m *memSpend) AddSpend(_ context.Context, _ string, _ time.Time, usd float64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.total += usd
	return nil
}

func fill(value string, confidence, cost float64) ragenrich.FillResult {
	return ragenrich.FillResult{
		Value: &value, Confidence: confidence, CostUSD: cost, TokensIn: 900, TokensOut: 30,
		Citations: []ragenrich.Citation{{SourceID: "s1", DatasetID: "retail_catalog", Offset: 0, Text: "Item: " + value}},
	}
}

type fixture struct {
	rows  *fakeRows
	app   *fakeApp
	spend *memSpend
	deps  Deps
}

func newFixture() *fixture {
	f := &fixture{rows: &fakeRows{}, app: &fakeApp{fills: map[string]ragenrich.FillResult{}}, spend: &memSpend{}}
	f.deps = Deps{
		Rows: f.rows, Profiles: fakeProfiles{cols: []string{"stock_code", "description", "price", "customer_id"}},
		Datasets: fakeDatasets{ds: dataset.Dataset{ID: "online_retail", Version: 2, Status: dataset.StatusReady, Schema: dataset.Schema{PIIColumns: []string{"customer_id"}, EntityKey: []string{"stock_code"}}}},
		Apps: AppDeps{
			Installs: fakeInstalls{installs: []store.Install{{AppID: "rag-enrich", StackName: "ceap-dev-app-rag-enrich"}}},
			Secrets:  fakeSecrets{}, Invoker: f.app, Stage: "dev", Sleep: func(context.Context, time.Duration) error { return nil },
		},
		Spend: f.spend, Costs: func(string, string) float64 { return 0.0002 }, Catalog: "s3tablescatalog/ceap", Now: func() time.Time { return testNow },
	}
	return f
}

func buildSpec(capUSD float64) program.Spec {
	return program.Spec{Program: "catalog-fill", Arbitration: program.Arbitration{Budget: map[string]float64{BudgetKey: capUSD}}}
}

func enrichAction() program.Action {
	return program.Action{Kind: Kind, Method: "app:rag-enrich/grounded"}
}

func buildRun(mode string) chooser.RunRef {
	return chooser.RunRef{RunID: "run-1", ProgramID: "catalog-fill", Mode: mode, RunDay: "2026-12-13", DatasetID: "online_retail", SubjectColumn: "stock_code", DatasetVersion: 2}
}
