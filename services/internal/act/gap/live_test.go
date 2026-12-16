package gap

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/chooser"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memRunStore struct {
	runs     map[string]store.Run
	order    []string
	approved map[int]store.Run
	direct   map[string]bool
	err      error
}

func newMemRunStore() *memRunStore {
	return &memRunStore{runs: map[string]store.Run{}, approved: map[int]store.Run{}, direct: map[string]bool{}}
}

func (m *memRunStore) ClaimRun(_ context.Context, r store.Run) error {
	for _, id := range m.order {
		old := m.runs[id]
		if old.Mode == r.Mode && old.ProgramVersion == r.ProgramVersion && old.RunDay == r.RunDay && store.IsActive(old.Status) {
			return &store.ActiveRunError{RunID: id}
		}
	}
	m.runs[r.RunID], m.order = r, append(m.order, r.RunID)
	return nil
}

func (m *memRunStore) GetRun(_ context.Context, id string) (store.Run, error) {
	r, ok := m.runs[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	return r, nil
}

func (m *memRunStore) FindApproval(_ context.Context, _ string, version int) (store.Run, bool, error) {
	r, ok := m.approved[version]
	return r, ok, m.err
}

func (m *memRunStore) RejectRun(_ context.Context, id, _, _ string, at time.Time) (store.Run, error) {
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

func (m *memRunStore) ApproveRun(_ context.Context, id, by, via string, at time.Time) (store.Run, error) {
	r, ok := m.runs[id]
	if !ok {
		return store.Run{}, store.ErrRunNotFound
	}
	if r.Status != store.StatusAwaitingApproval {
		return store.Run{}, store.ErrNotAwaitingApproval
	}
	r.Status, r.ApprovedBy, r.ApprovedVia, r.ApprovedAt = store.StatusRunning, by, via, at
	m.runs[id], m.direct[id] = r, true
	if _, ok := m.approved[r.ProgramVersion]; !ok {
		m.approved[r.ProgramVersion] = r
	}
	return r, nil
}

func (m *memRunStore) UpdateRunStatus(_ context.Context, id, status string, _ *chooser.Preview, _, _ string) error {
	r := m.runs[id]
	r.Status = status
	m.runs[id] = r
	return nil
}

func buildLiveDeps() (Deps, *memRunStore, *fakeStarter) {
	deps, _, starter, _ := buildDeps()
	runs := newMemRunStore()
	n := 0
	deps.Runs, deps.Executors = runs, fakeExecutors{err: store.ErrExecutorNotConnected}
	deps.NewID = func() string {
		n++
		return fmt.Sprintf("01JF3Q8M6Y4K2T9W0B5N7C%04d", n)
	}
	return deps, runs, starter
}

func TestStartLiveRunWaitsForTheFirstApproval(t *testing.T) {
	deps, runs, starter := buildLiveDeps()
	r, err := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill", RunDay: "2026-12-09"})
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != store.StatusAwaitingApproval || r.Mode != store.ModeLive || len(starter.in) != 0 {
		t.Fatalf("run %+v, starts %d", r, len(starter.in))
	}
	approved, err := ApproveRun(context.Background(), deps, r.RunID, "user-sub", "person", DecisionApprove)
	if err != nil {
		t.Fatal(err)
	}
	if approved.Status != store.StatusRunning || approved.ApprovedBy != "user-sub" || !approved.ApprovedAt.Equal(now) {
		t.Fatalf("approved %+v", approved)
	}
	if len(starter.in) != 1 || starter.in[0].Mode != store.ModeLive {
		t.Fatalf("starts %+v", starter.in)
	}
	runs.runs[r.RunID] = store.Run{RunID: r.RunID, Mode: store.ModeLive, Status: "succeeded", ProgramVersion: 3}
	next, err := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill", RunDay: "2026-12-10"})
	if err != nil || next.Status != store.StatusRunning || next.ApprovedBy != "user-sub" || len(starter.in) != 2 {
		t.Fatalf("an approved version starts at once: %+v, %v", next, err)
	}
}

func TestApproveRunErrors(t *testing.T) {
	deps, runs, _ := buildLiveDeps()
	r, _ := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"})
	if _, err := ApproveRun(context.Background(), deps, r.RunID, "", "person", DecisionApprove); !errors.Is(err, ErrApprovalRequiresPerson) {
		t.Fatalf("no person: %v", err)
	}
	if _, err := ApproveRun(context.Background(), deps, r.RunID, "a", "person", DecisionApprove); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRun(context.Background(), deps, r.RunID, "b", "person", DecisionApprove); !errors.Is(err, store.ErrNotAwaitingApproval) {
		t.Fatalf("twice: %v", err)
	}
	if _, err := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"}); err == nil {
		t.Fatal("a running live run of the same day must block a second one")
	}
	runs.err = errBoom
	if _, err := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill", RunDay: "2026-12-11"}); !errors.Is(err, errBoom) {
		t.Fatalf("store error: %v", err)
	}
	if _, err := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "nope"}); err == nil {
		t.Fatal("an unknown program must fail")
	}
}

type fakeExecutors struct {
	cfg store.ExecutorConfig
	err error
}

func (f fakeExecutors) GetExecutorConfig(context.Context, string, string) (store.ExecutorConfig, error) {
	return f.cfg, f.err
}

func TestApproveRunChecksTheApprovers(t *testing.T) {
	cases := []struct {
		name, person, decision string
		executors              fakeExecutors
		want                   error
		status                 string
	}{
		{"listed approver", "sub-mia", DecisionApprove, fakeExecutors{cfg: store.ExecutorConfig{ApproverIDs: []string{"sub-mia"}}}, nil, store.StatusRunning},
		{"not listed", "sub-bob", DecisionApprove, fakeExecutors{cfg: store.ExecutorConfig{ApproverIDs: []string{"sub-mia"}}}, ErrNotAnApprover, store.StatusAwaitingApproval},
		{"no list", "sub-bob", DecisionApprove, fakeExecutors{}, nil, store.StatusRunning},
		{"read fails", "sub-bob", DecisionApprove, fakeExecutors{err: errBoom}, errBoom, store.StatusAwaitingApproval},
		{"reject", "sub-mia", DecisionReject, fakeExecutors{err: store.ErrExecutorNotConnected}, nil, store.StatusRejected},
		{"bad decision", "sub-mia", "maybe", fakeExecutors{}, dataset.ErrInvalid, store.StatusAwaitingApproval},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, runs, starter := buildLiveDeps()
			deps.Executors = c.executors
			r, _ := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"})
			_, err := ApproveRun(context.Background(), deps, r.RunID, c.person, "person", c.decision)
			if !errors.Is(err, c.want) || runs.runs[r.RunID].Status != c.status {
				t.Fatalf("err %v, status %s", err, runs.runs[r.RunID].Status)
			}
			if c.decision == DecisionReject && len(starter.in) != 0 {
				t.Fatalf("a rejected run started: %+v", starter.in)
			}
		})
	}
}

func TestRejectRunEmitsRunCompleted(t *testing.T) {
	deps, _, _ := buildLiveDeps()
	events := &fakeEvents{}
	deps.Events = events
	r, _ := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"})
	if _, err := ApproveRun(context.Background(), deps, r.RunID, "sub-mia", "person", DecisionReject); err != nil {
		t.Fatal(err)
	}
	if _, err := ApproveRun(context.Background(), deps, r.RunID, "sub-mia", "person", DecisionReject); !errors.Is(err, store.ErrNotAwaitingApproval) {
		t.Fatalf("err = %v", err)
	}
	events.err = errBoom
	r2, _ := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill", RunDay: "2026-12-11"})
	if _, err := ApproveRun(context.Background(), deps, r2.RunID, "sub-mia", "person", DecisionReject); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestApproveRunMarksTheRunFailedWhenItCannotStart(t *testing.T) {
	deps, runs, starter := buildLiveDeps()
	r, _ := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"})
	starter.err = errBoom
	if _, err := ApproveRun(context.Background(), deps, r.RunID, "a", "person", DecisionApprove); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
	if runs.runs[r.RunID].Status != "failed" {
		t.Fatalf("status = %s", runs.runs[r.RunID].Status)
	}
	approved := newMemRunStore()
	approved.approved[3] = store.Run{ApprovedBy: "a"}
	deps.Runs = approved
	if _, err := StartLiveRun(context.Background(), deps, PreviewRequest{ProgramID: "catalog-fill"}); !errors.Is(err, errBoom) {
		t.Fatalf("err = %v", err)
	}
}

func TestPropertyARunningLiveRunHasAnApproval(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		deps, runs, _ := buildLiveDeps()
		deps.Programs = &fakePrograms{latest: 3}
		for range rapid.IntRange(1, 30).Draw(t, "steps") {
			if rapid.Bool().Draw(t, "start") || len(runs.order) == 0 {
				req := PreviewRequest{
					ProgramID: "catalog-fill", Version: rapid.IntRange(1, 3).Draw(t, "version"),
					RunDay: fmt.Sprintf("2026-12-%02d", rapid.IntRange(10, 13).Draw(t, "day")),
				}
				_, _ = StartLiveRun(context.Background(), deps, req)
				continue
			}
			id := rapid.SampledFrom(runs.order).Draw(t, "run")
			_, _ = ApproveRun(context.Background(), deps, id, rapid.SampledFrom([]string{"", "user-sub"}).Draw(t, "person"), "person", DecisionApprove)
		}
		checkRunningLiveRunsHaveApproval(t, runs)
	})
}

func checkRunningLiveRunsHaveApproval(t *rapid.T, runs *memRunStore) {
	approvedBefore := map[int]bool{}
	for _, id := range runs.order {
		r := runs.runs[id]
		approvedHere := runs.direct[id]
		if r.Status == store.StatusRunning && (r.ApprovedBy == "" || !approvedHere && !approvedBefore[r.ProgramVersion]) {
			t.Fatalf("run %s of version %d is running without an approval", id, r.ProgramVersion)
		}
		if approvedHere {
			approvedBefore[r.ProgramVersion] = true
		}
	}
}
