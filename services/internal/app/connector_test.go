package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/go-cmp/cmp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/dataset"
)

var connectorNow = time.Date(2026, 12, 11, 6, 0, 0, 0, time.UTC)

type memoryConnectors struct {
	mu      sync.Mutex
	links   map[string]ConnectorLink
	locks   map[string]lockEntry
	runs    []ConnectorRun
	getErr  error
	lockErr error
}

type lockEntry struct {
	runID     string
	expiresAt time.Time
}

func newMemoryConnectors(link ConnectorLink) *memoryConnectors {
	return &memoryConnectors{links: map[string]ConnectorLink{link.DatasetID + "/" + link.AppID: link}, locks: map[string]lockEntry{}}
}

func (m *memoryConnectors) GetConnector(_ context.Context, datasetID, appID string) (ConnectorLink, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	link, ok := m.links[datasetID+"/"+appID]
	if m.getErr != nil {
		return ConnectorLink{}, m.getErr
	}
	if !ok {
		return ConnectorLink{}, ErrConnectorNotEnabled
	}
	return link, nil
}

func (m *memoryConnectors) TakeConnectorLock(_ context.Context, datasetID, runID string, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.lockErr != nil {
		return m.lockErr
	}
	if held, ok := m.locks[datasetID]; ok && held.expiresAt.After(now) {
		return ErrConnectorBusy
	}
	m.locks[datasetID] = lockEntry{runID: runID, expiresAt: now.Add(ConnectorLockTTL)}
	return nil
}

func (m *memoryConnectors) ReleaseConnectorLock(_ context.Context, datasetID, runID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.locks[datasetID].runID == runID {
		delete(m.locks, datasetID)
	}
	return nil
}

func (m *memoryConnectors) RecordConnectorRun(_ context.Context, run ConnectorRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.runs = append(m.runs, run)
	return nil
}

type memoryVersions struct {
	mu       sync.Mutex
	versions []dataset.Dataset
}

func (m *memoryVersions) GetLatestDataset(_ context.Context, id string) (dataset.Dataset, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.versions) == 0 {
		return dataset.Dataset{}, fmt.Errorf("dataset %s: %w", id, dataset.ErrNotFound)
	}
	return m.versions[len(m.versions)-1], nil
}

func (m *memoryVersions) PutDatasetVersion(_ context.Context, d dataset.Dataset) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if d.Version != len(m.versions)+1 {
		return dataset.ErrVersionTaken
	}
	m.versions = append(m.versions, d)
	return nil
}

func (m *memoryVersions) GetDatasetVersion(context.Context, string, int) (dataset.Dataset, error) {
	return dataset.Dataset{}, dataset.ErrNotFound
}

func (m *memoryVersions) PutSchema(context.Context, string, int, dataset.Schema) error { return nil }

func (m *memoryVersions) FailPendingVersion(_ context.Context, _ string, version int, reason string, _ time.Time) error {
	m.setStatus(version, dataset.StatusFailed, reason)
	return nil
}

func (m *memoryVersions) setStatus(version int, status dataset.Status, reason string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.versions[version-1].Status, m.versions[version-1].Reason = status, reason
}

func (m *memoryVersions) latestReady() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := len(m.versions) - 1; i >= 0; i-- {
		if m.versions[i].Status == dataset.StatusReady {
			return m.versions[i].Version
		}
	}
	return 0
}

type fakePresigner struct{ keys []string }

func (f *fakePresigner) PresignUpload(_ context.Context, key string, maxBytes int64, _ time.Duration) (dataset.Upload, error) {
	f.keys = append(f.keys, key)
	return dataset.Upload{URL: "https://landing.example.org/", Fields: map[string]string{"key": key, "max": fmt.Sprint(maxBytes)}}, nil
}

type fakeKeys struct{ err error }

func (f fakeKeys) GetSecret(_ context.Context, name string) ([]byte, error) {
	return []byte("key-" + name), f.err
}

type connectorInvoker struct {
	reply   func(req ConnectorRequest) ([]byte, error)
	target  Target
	request ConnectorRequest
	badSig  bool
}

func (c *connectorInvoker) InvokeApp(_ context.Context, target Target, call SignedCall) ([]byte, error) {
	c.target = target
	c.badSig = !VerifySignature([]byte("key-ceap/dev/app/csv-url-connector/signing-key"), call.Body, call.Signature)
	if err := json.Unmarshal(call.Body, &c.request); err != nil {
		return nil, err
	}
	return c.reply(c.request)
}

func replyWith(status, result string) func(ConnectorRequest) ([]byte, error) {
	return func(ConnectorRequest) ([]byte, error) {
		return fmt.Appendf(nil, `{"contract":1,"status":%q,"result":%s}`, status, result), nil
	}
}

func buildLink() ConnectorLink {
	return ConnectorLink{
		DatasetID: "online_retail", AppID: "csv-url-connector", Name: "daily",
		Target: Target{Runtime: TargetLambda, Name: "ceap-dev-app-csv-url-connector"},
		Config: map[string]string{"url": "https://data.example.org/retail.csv"},
	}
}

type connectorFixture struct {
	store    *memoryConnectors
	versions *memoryVersions
	presign  *fakePresigner
	invoker  *connectorInvoker
	deps     ConnectorDeps
}

func newConnectorFixture(reply func(ConnectorRequest) ([]byte, error)) *connectorFixture {
	f := &connectorFixture{store: newMemoryConnectors(buildLink()), versions: &memoryVersions{}, presign: &fakePresigner{}, invoker: &connectorInvoker{reply: reply}}
	var n atomic.Int64
	f.deps = ConnectorDeps{
		Connectors: f.store, Datasets: f.versions, Versions: f.versions, Presigner: f.presign, Invoker: f.invoker,
		Keys: fakeKeys{}, Stage: "dev", NewRunID: func() string { return fmt.Sprintf("run-%d", n.Add(1)) },
	}
	return f
}

func TestTriggerConnectorSendsASignedPresignedUpload(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{"bytes":120}`))
	run, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow)
	if err != nil {
		t.Fatal(err)
	}
	want := ConnectorRun{RunID: "run-1", DatasetID: "online_retail", AppID: "csv-url-connector", Version: 1, Status: RunUploaded, At: connectorNow}
	if diff := cmp.Diff(want, run); diff != "" {
		t.Fatalf("run (-want +got):\n%s", diff)
	}
	req := f.invoker.request
	if f.invoker.badSig || req.Contract != Contract || req.RunID != "run-1" || req.Version != 1 || req.Config["url"] != "https://data.example.org/retail.csv" {
		t.Fatalf("request %+v bad signature %v", req, f.invoker.badSig)
	}
	if req.Upload.Fields["key"] != "uploads/online_retail/1/connector.csv" || req.MaxBytes != dataset.MaxUploadBytes || f.invoker.target.Name != "ceap-dev-app-csv-url-connector" {
		t.Fatalf("upload %+v max %d target %+v", req.Upload, req.MaxBytes, f.invoker.target)
	}
	if f.versions.versions[0].Status != dataset.StatusPendingUpload || len(f.store.locks) != 0 || len(f.store.runs) != 1 {
		t.Fatalf("versions %+v locks %v runs %v", f.versions.versions, f.store.locks, f.store.runs)
	}
}

func TestTriggerConnectorMarksTheVersionFailed(t *testing.T) {
	cases := []struct {
		name   string
		reply  func(ConnectorRequest) ([]byte, error)
		keyErr error
		reason string
	}{
		{"app reports failure", replyWith(StatusFailed, `{"error":"source returned status 404"}`), nil, "source returned status 404"},
		{"app fails without a reason", replyWith(StatusFailed, `{}`), nil, "the connector replied failed"},
		{"bad reply", func(ConnectorRequest) ([]byte, error) { return []byte("nope"), nil }, nil, "reply does not match"},
		{"invoke fails", func(ConnectorRequest) ([]byte, error) { return nil, errors.New("boom") }, nil, "boom"},
		{"no signing key", replyWith(StatusSent, `{}`), errors.New("no key"), "read signing key: no key"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newConnectorFixture(tc.reply)
			f.deps.Keys = fakeKeys{err: tc.keyErr}
			run, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow)
			if err != nil {
				t.Fatal(err)
			}
			got := f.versions.versions[0]
			if run.Status != RunFailed || !strings.Contains(run.Reason, tc.reason) || got.Status != dataset.StatusFailed || got.Reason != run.Reason {
				t.Fatalf("run %+v version %+v", run, got)
			}
		})
	}
}

func TestTriggerConnectorRecordsARegisterFailure(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	f.versions.versions = []dataset.Dataset{{ID: "online_retail", Version: 1, Status: dataset.StatusIngesting}}
	run, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow)
	if err != nil || run.Status != RunFailed || run.Version != 0 || !strings.Contains(run.Reason, "still being ingested") {
		t.Fatalf("run %+v err %v", run, err)
	}
}

func TestTriggerConnectorStopsEarly(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	if _, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "other", connectorNow); !errors.Is(err, ErrConnectorNotEnabled) {
		t.Fatalf("err = %v", err)
	}
	f.store.locks["online_retail"] = lockEntry{runID: "old", expiresAt: connectorNow.Add(time.Minute)}
	if _, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow); !errors.Is(err, ErrConnectorBusy) {
		t.Fatalf("err = %v", err)
	}
	if len(f.presign.keys) != 0 || len(f.store.runs) != 0 {
		t.Fatalf("a skipped trigger did work: %v %v", f.presign.keys, f.store.runs)
	}
	if _, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow.Add(time.Hour)); err != nil {
		t.Fatalf("an expired lock blocked the run: %v", err)
	}
}

type failingRecorder struct{ *memoryConnectors }

func (failingRecorder) RecordConnectorRun(context.Context, ConnectorRun) error {
	return errors.New("table down")
}

func TestTriggerConnectorReportsARecordError(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	f.deps.Connectors = failingRecorder{f.store}
	run, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow)
	if err == nil || run.Status != RunUploaded || len(f.store.locks) != 0 {
		t.Fatalf("run %+v err %v locks %v", run, err, f.store.locks)
	}
}

func TestOneConnectorRunHoldsTheLock(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		triggers := rapid.IntRange(2, 12).Draw(rt, "triggers")
		var active, most atomic.Int64
		f := newConnectorFixture(func(ConnectorRequest) ([]byte, error) {
			now := active.Add(1)
			raiseMax(&most, now)
			time.Sleep(time.Millisecond)
			active.Add(-1)
			return []byte(`{"contract":1,"status":"sent","result":{}}`), nil
		})
		var wg sync.WaitGroup
		var ran atomic.Int64
		for range triggers {
			wg.Go(func() {
				if _, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow); err == nil {
					ran.Add(1)
				}
			})
		}
		wg.Wait()
		if most.Load() > 1 || ran.Load() < 1 {
			rt.Fatalf("at most one run may hold the lock: most %d ran %d", most.Load(), ran.Load())
		}
	})
}

func TestFailedRunsKeepTheLastGoodVersion(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		outcomes := rapid.SliceOfN(rapid.Bool(), 1, 10).Draw(rt, "outcomes")
		var f *connectorFixture
		f = newConnectorFixture(func(req ConnectorRequest) ([]byte, error) {
			if !outcomes[req.Version-1] {
				return []byte(`{"contract":1,"status":"failed","result":{"error":"unreachable"}}`), nil
			}
			f.versions.setStatus(req.Version, dataset.StatusReady, "")
			return []byte(`{"contract":1,"status":"sent","result":{}}`), nil
		})
		good := 0
		for i, ok := range outcomes {
			if _, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow); err != nil {
				rt.Fatal(err)
			}
			if ok {
				good = i + 1
			}
			if got := f.versions.latestReady(); got != good {
				rt.Fatalf("after run %d the latest READY version is %d, want %d", i+1, got, good)
			}
		}
	})
}

func raiseMax(most *atomic.Int64, now int64) {
	for old := most.Load(); now > old; old = most.Load() {
		if most.CompareAndSwap(old, now) {
			return
		}
	}
}

func TestRunScheduledConnectorSkipsWhenBusy(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	ev := ScheduledRun{AppID: "csv-url-connector", DatasetID: "online_retail"}
	if run, ran, err := RunScheduledConnector(context.Background(), f.deps, ev, connectorNow); err != nil || !ran || run.Status != RunUploaded {
		t.Fatalf("run %+v ran %v err %v", run, ran, err)
	}
	f.store.locks["online_retail"] = lockEntry{runID: "other", expiresAt: connectorNow.Add(time.Hour)}
	if _, ran, err := RunScheduledConnector(context.Background(), f.deps, ev, connectorNow); err != nil || ran {
		t.Fatalf("a held lock must skip the run: ran %v err %v", ran, err)
	}
	ev.DatasetID = "missing"
	if _, ran, err := RunScheduledConnector(context.Background(), f.deps, ev, connectorNow); !errors.Is(err, ErrConnectorNotEnabled) || ran {
		t.Fatalf("ran %v err %v", ran, err)
	}
}
