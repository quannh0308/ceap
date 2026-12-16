package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

const connectorManifest = "app: csv-url-connector\nversion: 1.0.0\npublisher: ceap\nsummary: Pull a CSV.\ncontract: 1\n" +
	"provides:\n  connectors:\n    - name: daily\n      schedule: rate(1 day)\n      runtime: lambda\n" +
	"config:\n  - key: url\n    required: true\npermissions:\n  - network: [data.example.org]\n"

type fakeConnectorRegistry struct {
	links    map[string]app.ConnectorLink
	runs     []app.ConnectorRun
	locked   bool
	listErr  error
	putErr   error
	released int
}

func (f *fakeConnectorRegistry) GetConnector(_ context.Context, datasetID, appID string) (app.ConnectorLink, error) {
	link, ok := f.links[datasetID+"/"+appID]
	if !ok {
		return app.ConnectorLink{}, app.ErrConnectorNotEnabled
	}
	return link, nil
}

func (f *fakeConnectorRegistry) TakeConnectorLock(context.Context, string, string, time.Time) error {
	if f.locked {
		return app.ErrConnectorBusy
	}
	return nil
}

func (f *fakeConnectorRegistry) ReleaseConnectorLock(context.Context, string, string) error {
	f.released++
	return nil
}

func (f *fakeConnectorRegistry) RecordConnectorRun(_ context.Context, run app.ConnectorRun) error {
	f.runs = append(f.runs, run)
	return nil
}

func (f *fakeConnectorRegistry) PutConnector(_ context.Context, link app.ConnectorLink) error {
	f.links[link.DatasetID+"/"+link.AppID] = link
	return f.putErr
}

func (f *fakeConnectorRegistry) DeleteConnector(_ context.Context, datasetID, appID string) error {
	delete(f.links, datasetID+"/"+appID)
	return nil
}

func (f *fakeConnectorRegistry) ListConnectors(context.Context, string) ([]app.ConnectorLink, error) {
	out := []app.ConnectorLink{}
	for k := range f.links {
		out = append(out, f.links[k])
	}
	return out, f.listErr
}

func (f *fakeConnectorRegistry) ListAppConnectors(_ context.Context, appID string) ([]app.ConnectorLink, error) {
	out := []app.ConnectorLink{}
	for k := range f.links {
		if f.links[k].AppID == appID {
			out = append(out, f.links[k])
		}
	}
	return out, f.listErr
}

type fakeConnectorSchedules struct {
	put     []string
	deleted []string
	err     error
}

func (f *fakeConnectorSchedules) PutConnectorSchedule(_ context.Context, link *app.ConnectorLink) error {
	f.put = append(f.put, link.ScheduleName+" "+link.Schedule)
	return f.err
}

func (f *fakeConnectorSchedules) DeleteConnectorSchedule(_ context.Context, name string) error {
	f.deleted = append(f.deleted, name)
	return f.err
}

type replyInvoker struct{ reply string }

func (r replyInvoker) InvokeApp(context.Context, app.Target, app.SignedCall) ([]byte, error) {
	return []byte(r.reply), nil
}

type keyReader struct{}

func (keyReader) GetSecret(context.Context, string) ([]byte, error) { return []byte("k"), nil }

type noFailer struct{}

func (noFailer) FailPendingVersion(context.Context, string, int, string, time.Time) error { return nil }

type connectorTest struct {
	deps      Deps
	registry  *fakeConnectorRegistry
	schedules *fakeConnectorSchedules
	apps      *fakeAppRegistry
}

func newConnectorTest(t *testing.T, person string) *connectorTest {
	t.Helper()
	catalog, err := app.LoadCatalog(fstest.MapFS{"csv-url-connector/app.yaml": {Data: []byte(connectorManifest)}})
	if err != nil {
		t.Fatal(err)
	}
	c := &connectorTest{registry: &fakeConnectorRegistry{links: map[string]app.ConnectorLink{}}, schedules: &fakeConnectorSchedules{}}
	c.apps = &fakeAppRegistry{installs: map[string]store.Install{"csv-url-connector": {AppID: "csv-url-connector", StackName: "ceap-dev-app-csv-url-connector"}}}
	run := app.ConnectorDeps{
		Connectors: c.registry, Datasets: &fakeDatasets{}, Versions: noFailer{}, Presigner: fakePresigner{},
		Invoker: replyInvoker{reply: `{"contract":1,"status":"sent","result":{}}`}, Keys: keyReader{}, Stage: "dev",
		NewRunID: func() string { return "run-1" },
	}
	c.deps = Deps{
		Apps: catalog, AppRegistry: c.apps, Datasets: &fakeDatasets{latest: &dataset.Dataset{ID: "online_retail", Version: 2, Status: dataset.StatusFailed, Reason: "source returned 404"}},
		Person: func(context.Context) string { return person }, Connectors: ConnectorDeps{Registry: c.registry, Schedules: c.schedules, Run: run},
	}
	return c
}

func (c *connectorTest) call(t *testing.T, method, path, body string) (code int, out map[string]any) {
	t.Helper()
	c.deps.Now = func() time.Time { return fixedNow }
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	newTestHandler(config.Config{Stage: "dev"}, c.deps).ServeHTTP(rec, req)
	out = map[string]any{}
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("body %q: %v", rec.Body.String(), err)
		}
	}
	return rec.Code, out
}

const connectorPath = "/apps/csv-url-connector/connectors/online_retail"

func TestEnableConnectorCreatesTheSchedule(t *testing.T) {
	c := newConnectorTest(t, "sub-mia")
	code, out := c.call(t, http.MethodPut, connectorPath, `{"config":{"url":"https://data.example.org/retail.csv"}}`)
	if code != http.StatusOK || out["scheduleName"] != "ceap-dev-app-csv-url-connector-online_retail" || out["enabledBy"] != "sub-mia" {
		t.Fatalf("code %d out %v", code, out)
	}
	link := c.registry.links["online_retail/csv-url-connector"]
	if link.Target.Name != "ceap-dev-app-csv-url-connector" || link.Name != "daily" || len(c.schedules.put) != 1 || c.schedules.put[0] != "ceap-dev-app-csv-url-connector-online_retail rate(1 day)" {
		t.Fatalf("link %+v schedules %v", link, c.schedules.put)
	}
}

func TestEnableConnectorRejects(t *testing.T) {
	cases := []struct {
		name, person, path, body string
		edit                     func(*connectorTest)
		code                     int
	}{
		{"no person", "", connectorPath, `{"config":{"url":"https://data.example.org/a.csv"}}`, nil, http.StatusUnauthorized},
		{"no body", "sub-mia", connectorPath, ``, nil, http.StatusBadRequest},
		{"unknown app", "sub-mia", "/apps/nope-app/connectors/online_retail", `{"config":{}}`, nil, http.StatusNotFound},
		{"bad dataset", "sub-mia", "/apps/csv-url-connector/connectors/Bad-Id", `{"config":{}}`, nil, http.StatusBadRequest},
		{"other host", "sub-mia", connectorPath, `{"config":{"url":"https://evil.example.net/a.csv"}}`, nil, http.StatusBadRequest},
		{"missing url", "sub-mia", connectorPath, `{"config":{}}`, nil, http.StatusBadRequest},
		{"unknown connector", "sub-mia", connectorPath, `{"connector":"weekly","config":{}}`, nil, http.StatusBadRequest},
		{"long name", "sub-mia", "/apps/csv-url-connector/connectors/" + strings.Repeat("a", 40), `{"config":{"url":"https://data.example.org/a.csv"}}`, nil, http.StatusBadRequest},
		{"not installed", "sub-mia", connectorPath, `{"config":{"url":"https://data.example.org/a.csv"}}`, func(c *connectorTest) { delete(c.apps.installs, "csv-url-connector") }, http.StatusNotFound},
		{"no scheduler", "sub-mia", connectorPath, `{"config":{}}`, func(c *connectorTest) { c.deps.Connectors.Schedules = nil }, http.StatusBadRequest},
		{"schedule fails", "sub-mia", connectorPath, `{"config":{"url":"https://data.example.org/a.csv"}}`, func(c *connectorTest) { c.schedules.err = errors.New("down") }, http.StatusInternalServerError},
		{"store fails", "sub-mia", connectorPath, `{"config":{"url":"https://data.example.org/a.csv"}}`, func(c *connectorTest) { c.registry.putErr = errors.New("down") }, http.StatusInternalServerError},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := newConnectorTest(t, tc.person)
			if tc.edit != nil {
				tc.edit(c)
			}
			if code, out := c.call(t, http.MethodPut, tc.path, tc.body); code != tc.code {
				t.Fatalf("code %d out %v", code, out)
			}
		})
	}
}

func TestDisableConnectorDeletesTheSchedule(t *testing.T) {
	c := newConnectorTest(t, "sub-mia")
	if code, _ := c.call(t, http.MethodPut, connectorPath, `{"config":{"url":"https://data.example.org/a.csv"}}`); code != http.StatusOK {
		t.Fatalf("enable %d", code)
	}
	if code, out := c.call(t, http.MethodDelete, connectorPath, ""); code != http.StatusNoContent || len(c.registry.links) != 0 {
		t.Fatalf("code %d out %v", code, out)
	}
	if len(c.schedules.deleted) != 1 || c.schedules.deleted[0] != "ceap-dev-app-csv-url-connector-online_retail" {
		t.Fatalf("deleted %v", c.schedules.deleted)
	}
	if code, out := c.call(t, http.MethodDelete, connectorPath, ""); code != http.StatusNotFound || out["code"] != "connector_not_enabled" {
		t.Fatalf("code %d out %v", code, out)
	}
	c.deps.Person = func(context.Context) string { return "" }
	if code, _ := c.call(t, http.MethodDelete, connectorPath, ""); code != http.StatusUnauthorized {
		t.Fatalf("code %d", code)
	}
	c.schedules.err = errors.New("down")
	c.deps.Person = func(context.Context) string { return "sub-mia" }
	c.registry.links["online_retail/csv-url-connector"] = app.ConnectorLink{ScheduleName: "s"}
	if code, _ := c.call(t, http.MethodDelete, connectorPath, ""); code != http.StatusInternalServerError {
		t.Fatalf("code %d", code)
	}
}

type fakeRunStore struct {
	queued []app.ConnectorRun
	err    error
}

func (f *fakeRunStore) PutQueuedRun(_ context.Context, run app.ConnectorRun) error {
	f.queued = append(f.queued, run)
	return f.err
}
func (f *fakeRunStore) ClaimRun(context.Context, app.ConnectorRun, int, time.Time) error { return nil }
func (f *fakeRunStore) FinishRun(context.Context, app.ConnectorRun, time.Time) error     { return nil }
func (f *fakeRunStore) FailRun(context.Context, app.ConnectorRun, time.Time) error       { return nil }
func (f *fakeRunStore) GetRun(_ context.Context, id string) (app.RunRecord, error) {
	for _, r := range f.queued {
		if r.RunID == id {
			started := r.At
			return app.RunRecord{ConnectorRun: r, StartedAt: &started}, f.err
		}
	}
	return app.RunRecord{}, app.ErrRunNotFound
}

type fakeWorkQueue struct{ items []app.WorkItem }

func (f *fakeWorkQueue) SendWork(_ context.Context, item app.WorkItem) error {
	f.items = append(f.items, item)
	return nil
}

func TestRunConnectorQueuesAWorkItem(t *testing.T) {
	c := newConnectorTest(t, "sub-mia")
	runs, queue := &fakeRunStore{}, &fakeWorkQueue{}
	c.deps.Connectors.Runs, c.deps.Connectors.Queue = runs, queue
	c.registry.links["online_retail/csv-url-connector"] = app.ConnectorLink{DatasetID: "online_retail", AppID: "csv-url-connector", Target: app.Target{Runtime: "lambda", Name: "fn"}}
	code, out := c.call(t, http.MethodPost, connectorPath+"/runs", "")
	if code != http.StatusAccepted || out["status"] != "queued" || out["runId"] != "run-1" || len(queue.items) != 1 || queue.items[0].IdempotencyKey != "ceap:run-1:1" {
		t.Fatalf("code %d out %v queue %v", code, out, queue.items)
	}
	if code, out := c.call(t, http.MethodGet, "/connector-runs/run-1", ""); code != http.StatusOK || out["status"] != "queued" || out["startedAt"] == nil {
		t.Fatalf("code %d out %v", code, out)
	}
	if code, out := c.call(t, http.MethodGet, "/connector-runs/nope", ""); code != http.StatusNotFound {
		t.Fatalf("code %d out %v", code, out)
	}
	c.deps.Person = func(context.Context) string { return "" }
	if code, _ := c.call(t, http.MethodPost, connectorPath+"/runs", ""); code != http.StatusUnauthorized {
		t.Fatalf("code %d", code)
	}
	c.deps.Person = func(context.Context) string { return "sub-mia" }
	c.deps.Connectors.Queue = nil
	if code, _ := c.call(t, http.MethodPost, connectorPath+"/runs", ""); code != http.StatusBadRequest {
		t.Fatalf("code %d", code)
	}
	c.deps.Connectors.Runs = nil
	if code, _ := c.call(t, http.MethodGet, "/connector-runs/run-1", ""); code != http.StatusBadRequest {
		t.Fatalf("code %d", code)
	}
	c.deps.Connectors.Registry = nil
	if code, _ := c.call(t, http.MethodPost, connectorPath+"/runs", ""); code != http.StatusBadRequest {
		t.Fatalf("code %d", code)
	}
}

func TestGetDatasetShowsTheLastConnectorFailure(t *testing.T) {
	c := newConnectorTest(t, "sub-mia")
	last := &app.ConnectorRun{RunID: "run-9", AppID: "csv-url-connector", DatasetID: "online_retail", Version: 2, Status: app.RunFailed, Reason: "source returned 404", At: fixedNow}
	c.registry.links["online_retail/csv-url-connector"] = app.ConnectorLink{DatasetID: "online_retail", AppID: "csv-url-connector", Name: "daily", Config: map[string]string{}, Last: last}
	code, out := c.call(t, http.MethodGet, "/datasets/online_retail", "")
	connectors, _ := out["connectors"].([]any)
	if code != http.StatusOK || out["status"] != "FAILED" || len(connectors) != 1 {
		t.Fatalf("code %d out %v", code, out)
	}
	lastRun := connectors[0].(map[string]any)["lastRun"].(map[string]any)
	if lastRun["status"] != "failed" || lastRun["reason"] != "source returned 404" {
		t.Fatalf("last run %v", lastRun)
	}
	c.registry.listErr = errors.New("down")
	if code, _ := c.call(t, http.MethodGet, "/datasets/online_retail", ""); code != http.StatusInternalServerError {
		t.Fatalf("code %d", code)
	}
}
