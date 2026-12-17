package app

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

type fakeLogs struct {
	started []string
	err     error
}

func (f *fakeLogs) Handles(appID, _ string) bool { return appID == "csv-url-connector" }

func (f *fakeLogs) Start(_ context.Context, datasetID, sourceID, _ string, _ time.Time) (int, error) {
	f.started = append(f.started, datasetID+"/"+sourceID)
	return 3, f.err
}

func handoffFixture(reply string, logs *fakeLogs) *connectorFixture {
	f := newConnectorFixture(replyWith(StatusHandoff, reply))
	link := buildLink()
	link.Config = map[string]string{"source": "hdfs_v1"}
	f.store = newMemoryConnectors(link)
	f.deps.Connectors, f.deps.Logs = f.store, logs
	return f
}

func TestAHandoffStartsTheLogRunAndRegistersNoUpload(t *testing.T) {
	logs := &fakeLogs{}
	f := handoffFixture(`{"source":"hdfs_v1"}`, logs)
	run, err := TriggerConnector(context.Background(), f.deps, "csv-url-connector", "online_retail", connectorNow)
	if err != nil {
		t.Fatal(err)
	}
	if run.Status != RunHandoff || run.Version != 1 || !strings.Contains(run.Reason, "log run 3") {
		t.Fatalf("run %+v", run)
	}
	if len(logs.started) != 1 || logs.started[0] != "online_retail/hdfs_v1" || len(f.presign.keys) != 0 || len(f.versions.versions) != 0 {
		t.Fatalf("started %v presigned %v versions %v", logs.started, f.presign.keys, f.versions.versions)
	}
	if f.invoker.request.Upload.URL != "" || f.invoker.request.Config["source"] != "hdfs_v1" {
		t.Fatalf("request %+v", f.invoker.request)
	}
}

func TestAHandoffFailsOnAnotherSourceOrNoSource(t *testing.T) {
	for reply, reason := range map[string]string{`{"source":"other"}`: "not the source hdfs_v1", `{}`: "without a source"} {
		logs := &fakeLogs{}
		run, _ := TriggerConnector(context.Background(), handoffFixture(reply, logs).deps, "csv-url-connector", "online_retail", connectorNow)
		if run.Status != RunFailed || !strings.Contains(run.Reason, reason) || len(logs.started) != 0 {
			t.Fatalf("reply %s: run %+v", reply, run)
		}
	}
	run, _ := TriggerConnector(context.Background(), handoffFixture(`{"source":"hdfs_v1"}`, &fakeLogs{err: errors.New("busy")}).deps, "csv-url-connector", "online_retail", connectorNow)
	if run.Status != RunFailed || !strings.Contains(run.Reason, "busy") {
		t.Fatalf("run %+v", run)
	}
}

func TestTheContractTakesTheHandoffStatus(t *testing.T) {
	if _, err := checkReply([]byte(`{"contract":1,"status":"handoff","result":{"source":"s"}}`), nil); err != nil {
		t.Fatal(err)
	}
}
