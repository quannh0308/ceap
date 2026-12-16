package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"pgregory.net/rapid"
)

type memoryRuns struct {
	mu      sync.Mutex
	runs    map[string]RunRecord
	putErr  error
	claimEr error
}

func newMemoryRuns() *memoryRuns { return &memoryRuns{runs: map[string]RunRecord{}} }

func (m *memoryRuns) PutQueuedRun(_ context.Context, run ConnectorRun) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.putErr != nil {
		return m.putErr
	}
	run.Status = RunQueued
	m.runs[run.RunID] = RunRecord{ConnectorRun: run}
	return nil
}

func (m *memoryRuns) ClaimRun(_ context.Context, run ConnectorRun, _ int, now time.Time) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.claimEr != nil {
		return m.claimEr
	}
	if got, ok := m.runs[run.RunID]; ok && got.Status != RunQueued {
		return ErrRunClaimed
	}
	run.Status = RunRunning
	m.runs[run.RunID] = RunRecord{ConnectorRun: run, StartedAt: &now}
	return nil
}

func (m *memoryRuns) FinishRun(_ context.Context, run ConnectorRun, now time.Time) error {
	return m.end(run, now, RunRunning)
}

func (m *memoryRuns) FailRun(_ context.Context, run ConnectorRun, now time.Time) error {
	return m.end(run, now, RunRunning, RunQueued, "")
}

func (m *memoryRuns) end(run ConnectorRun, now time.Time, from ...string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, s := range from {
		if m.runs[run.RunID].Status == s {
			m.runs[run.RunID] = RunRecord{ConnectorRun: run, EndedAt: &now}
			return nil
		}
	}
	return nil
}

func (m *memoryRuns) GetRun(_ context.Context, runID string) (RunRecord, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	got, ok := m.runs[runID]
	if !ok {
		return RunRecord{}, ErrRunNotFound
	}
	return got, nil
}

type memoryQueue struct {
	items []WorkItem
	err   error
}

func (q *memoryQueue) SendWork(_ context.Context, item WorkItem) error {
	q.items = append(q.items, item)
	return q.err
}

func newWorkDeps(f *connectorFixture) (WorkDeps, *memoryRuns, *memoryQueue) {
	runs, queue := newMemoryRuns(), &memoryQueue{}
	return WorkDeps{Connector: f.deps, Runs: runs, Queue: queue}, runs, queue
}

func TestParseWorkItem(t *testing.T) {
	tests := []struct {
		name, body string
		wantRun    string
		wantErr    error
	}{
		{"queued run", `{"kind":"connector_run","runId":"r1","appId":"a","datasetId":"d"}`, "r1", nil},
		{"scheduled run takes the message id", `{"appId":"a","datasetId":"d"}`, "msg-1", nil},
		{"not json", `{`, "", ErrBadWorkItem},
		{"unknown kind", `{"kind":"app_call","appId":"a","datasetId":"d"}`, "", ErrUnknownWorkKey},
		{"no dataset", `{"kind":"connector_run","appId":"a"}`, "", ErrBadWorkItem},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			item, err := ParseWorkItem(tc.body, "msg-1")
			if !errors.Is(err, tc.wantErr) || item.RunID != tc.wantRun {
				t.Fatalf("item %+v err %v", item, err)
			}
			if err == nil && item.IdempotencyKey != IdempotencyKey(tc.wantRun, 1) {
				t.Fatalf("key %s", item.IdempotencyKey)
			}
		})
	}
}

func TestQueueConnectorRunPutsAQueuedRunAndAWorkItem(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	deps, runs, queue := newWorkDeps(f)
	run, err := QueueConnectorRun(context.Background(), deps, "csv-url-connector", "online_retail", connectorNow)
	if err != nil || run.Status != RunQueued || run.RunID != "run-1" {
		t.Fatalf("run %+v err %v", run, err)
	}
	if len(queue.items) != 1 || queue.items[0].IdempotencyKey != "ceap:run-1:1" || runs.runs["run-1"].Status != RunQueued {
		t.Fatalf("queue %+v runs %+v", queue.items, runs.runs)
	}
	if len(f.versions.versions) != 0 {
		t.Fatal("queueing must not create a version")
	}
}

func TestQueueConnectorRunStopsEarly(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	deps, runs, queue := newWorkDeps(f)
	if _, err := QueueConnectorRun(context.Background(), deps, "csv-url-connector", "other", connectorNow); !errors.Is(err, ErrConnectorNotEnabled) {
		t.Fatalf("err %v", err)
	}
	runs.putErr = errors.New("boom")
	if _, err := QueueConnectorRun(context.Background(), deps, "csv-url-connector", "online_retail", connectorNow); err == nil {
		t.Fatal("want put error")
	}
	runs.putErr, queue.err = nil, errors.New("boom")
	if _, err := QueueConnectorRun(context.Background(), deps, "csv-url-connector", "online_retail", connectorNow); err == nil {
		t.Fatal("want send error")
	}
	deps.Queue = nil
	if _, err := QueueConnectorRun(context.Background(), deps, "csv-url-connector", "online_retail", connectorNow); !errors.Is(err, ErrNoQueue) {
		t.Fatalf("err %v", err)
	}
}

func TestDoWorkUploadsWithTheItemsRunIDAndKey(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	deps, runs, _ := newWorkDeps(f)
	item, _ := ParseWorkItem(`{"kind":"connector_run","runId":"r9","appId":"csv-url-connector","datasetId":"online_retail"}`, "m")
	run, err := DoWork(context.Background(), deps, item, 1, connectorNow)
	if err != nil || run.Status != RunUploaded || run.RunID != "r9" || run.Version != 1 {
		t.Fatalf("run %+v err %v", run, err)
	}
	if f.invoker.request.RunID != "r9" || runs.runs["r9"].Status != RunUploaded || runs.runs["r9"].EndedAt == nil {
		t.Fatalf("request %+v runs %+v", f.invoker.request, runs.runs)
	}
}

func TestDoWorkEndsBusyAndBrokenRunsFailed(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	deps, runs, _ := newWorkDeps(f)
	f.store.locks["online_retail"] = lockEntry{runID: "other", expiresAt: connectorNow.Add(time.Hour)}
	run, err := DoWork(context.Background(), deps, WorkItem{RunID: "r1", AppID: "csv-url-connector", DatasetID: "online_retail"}, 1, connectorNow)
	if err != nil || run.Status != RunFailed || run.Reason != ReasonBusy {
		t.Fatalf("run %+v err %v", run, err)
	}
	f.store.lockErr = errors.New("boom")
	run, err = DoWork(context.Background(), deps, WorkItem{RunID: "r2", AppID: "csv-url-connector", DatasetID: "online_retail"}, 1, connectorNow)
	if err == nil || run.Status != RunFailed || runs.runs["r2"].Status != RunFailed {
		t.Fatalf("run %+v err %v", run, err)
	}
	runs.claimEr = errors.New("boom")
	if _, err := DoWork(context.Background(), deps, WorkItem{RunID: "r3", AppID: "csv-url-connector", DatasetID: "online_retail"}, 1, connectorNow); err == nil {
		t.Fatal("want claim error")
	}
}

func TestGiveUpWorkMarksTheRunFailed(t *testing.T) {
	f := newConnectorFixture(replyWith(StatusSent, `{}`))
	deps, runs, _ := newWorkDeps(f)
	_ = runs.PutQueuedRun(context.Background(), ConnectorRun{RunID: "r1"})
	run, err := GiveUpWork(context.Background(), deps, WorkItem{RunID: "r1", AppID: "csv-url-connector", DatasetID: "online_retail"}, connectorNow)
	if err != nil || runs.runs["r1"].Status != RunFailed || run.Reason != ReasonGaveUp {
		t.Fatalf("runs %+v err %v", runs.runs, err)
	}
}

func TestDuplicateDeliveriesCreateOneVersion(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		f := newConnectorFixture(replyWith(StatusSent, `{}`))
		deps, runs, queue := newWorkDeps(f)
		run, err := QueueConnectorRun(context.Background(), deps, "csv-url-connector", "online_retail", connectorNow)
		if err != nil {
			t.Fatal(err)
		}
		deliveries := rapid.IntRange(1, 8).Draw(t, "deliveries")
		var wg sync.WaitGroup
		for i := range deliveries {
			wg.Add(1)
			go func() {
				defer wg.Done()
				_, _ = DoWork(context.Background(), deps, queue.items[0], i+1, connectorNow)
			}()
		}
		wg.Wait()
		if len(f.versions.versions) != 1 {
			t.Fatalf("%d deliveries made %d versions", deliveries, len(f.versions.versions))
		}
		if got := runs.runs[run.RunID].Status; got != RunUploaded {
			t.Fatalf("status %s", got)
		}
	})
}
