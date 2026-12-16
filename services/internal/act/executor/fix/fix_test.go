package fix

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var t0 = time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)

type memAttempts struct {
	items     map[string]store.FixAttempt
	createErr error
	moveErr   error
}

func newMemAttempts() *memAttempts { return &memAttempts{items: map[string]store.FixAttempt{}} }

func attemptID(a store.FixAttempt) string {
	return fmt.Sprintf("%s/%s/%d", a.Program, a.Subject, a.Attempt)
}

func (m *memAttempts) CreateAttempt(_ context.Context, a store.FixAttempt) (store.FixAttempt, bool, error) {
	if m.createErr != nil {
		return store.FixAttempt{}, false, m.createErr
	}
	if got, ok := m.items[attemptID(a)]; ok {
		return got, false, nil
	}
	m.items[attemptID(a)] = a
	return a, true, nil
}

func (m *memAttempts) MoveAttempt(_ context.Context, a store.FixAttempt, from, was string) (bool, error) {
	if m.moveErr != nil {
		return false, m.moveErr
	}
	got := m.items[attemptID(a)]
	if got.State != from || store.FormatStartedAt(got.StartedAt) != was {
		return false, nil
	}
	m.items[attemptID(a)] = a
	return true, nil
}

type fakeGlue struct {
	runs     map[string][]string
	args     []map[string]string
	startErr error
	findErr  error
}

func newFakeGlue() *fakeGlue { return &fakeGlue{runs: map[string][]string{}} }

func (g *fakeGlue) StartJobRun(_ context.Context, job string, args map[string]string) (string, error) {
	if g.startErr != nil {
		return "", g.startErr
	}
	id := fmt.Sprintf("jr_%d", len(g.args)+1)
	g.args = append(g.args, args)
	key := job + "/" + args[ActionIDArg]
	g.runs[key] = append(g.runs[key], id)
	return id, nil
}

func (g *fakeGlue) FindRunByAction(_ context.Context, job, actionID string) (runID string, found bool, err error) {
	ids := g.runs[job+"/"+actionID]
	if g.findErr != nil || len(ids) == 0 {
		return "", false, g.findErr
	}
	return ids[0], true, nil
}

func sampleAction(actionID string) Action {
	return Action{
		Program: "data-fix", Subject: "2026-01-10", ActionID: actionID, RunID: "r1", Job: "ceap-dev-taxi-load",
		Attempt: 1, Arguments: map[string]string{"--partition_day": "{{subject}}"},
	}
}

func stuckAttempt() store.FixAttempt {
	return store.FixAttempt{
		Program: "data-fix", Subject: "2026-01-10", Attempt: 1, ActionID: "a1", Job: "ceap-dev-taxi-load",
		State: store.FixStarting, StartedAt: t0,
	}
}

func TestRunFixStartsOneRunAndReturnsItOnRepeat(t *testing.T) {
	db, glue := newMemAttempts(), newFakeGlue()
	first, err := RunFix(context.Background(), db, glue, sampleAction("a1"), t0)
	if err != nil || first != "jr_1" {
		t.Fatalf("first = %q, %v", first, err)
	}
	again, err := RunFix(context.Background(), db, glue, sampleAction("a2"), t0.Add(time.Hour))
	if err != nil || again != first || len(glue.args) != 1 {
		t.Fatalf("again = %q, %v, starts %d", again, err, len(glue.args))
	}
	want := map[string]string{"--partition_day": "2026-01-10", ActionIDArg: "a1", RunIDArg: "r1"}
	if fmt.Sprint(glue.args[0]) != fmt.Sprint(want) {
		t.Fatalf("args = %v", glue.args[0])
	}
	if got := db.items["data-fix/2026-01-10/1"]; got.State != store.FixRunning || got.JobRunID != "jr_1" {
		t.Fatalf("attempt = %+v", got)
	}
}

func TestRunFixWaitsWhileAnotherStartIsYoung(t *testing.T) {
	db, glue := newMemAttempts(), newFakeGlue()
	db.items[attemptID(stuckAttempt())] = stuckAttempt()
	_, err := RunFix(context.Background(), db, glue, sampleAction("a2"), t0.Add(time.Minute))
	if !errors.Is(err, ErrStartInProgress) || len(glue.args) != 0 {
		t.Fatalf("err = %v, starts %d", err, len(glue.args))
	}
}

func TestRunFixRecoversAStuckStart(t *testing.T) {
	for _, found := range []bool{true, false} {
		db, glue := newMemAttempts(), newFakeGlue()
		db.items[attemptID(stuckAttempt())] = stuckAttempt()
		want, starts := "jr_1", 1
		if found {
			glue.runs["ceap-dev-taxi-load/a1"] = []string{"jr_lost"}
			want, starts = "jr_lost", 0
		}
		id, err := RunFix(context.Background(), db, glue, sampleAction("a2"), t0.Add(StuckAfter))
		saved := db.items[attemptID(stuckAttempt())]
		if err != nil || id != want || len(glue.args) != starts || saved.JobRunID != want {
			t.Fatalf("found %v: id %q, err %v, starts %d, saved %+v", found, id, err, len(glue.args), saved)
		}
	}
}

func TestRunFixErrors(t *testing.T) {
	boom := errors.New("boom")
	stuck := stuckAttempt()
	cases := []struct {
		name  string
		setup func(*memAttempts, *fakeGlue)
	}{
		{"create", func(m *memAttempts, _ *fakeGlue) { m.createErr = boom }},
		{"start", func(_ *memAttempts, g *fakeGlue) { g.startErr = boom }},
		{"record", func(m *memAttempts, _ *fakeGlue) { m.moveErr = boom }},
		{"stuck move", func(m *memAttempts, _ *fakeGlue) { m.items[attemptID(stuck)] = stuck; m.moveErr = boom }},
		{"find", func(m *memAttempts, g *fakeGlue) { m.items[attemptID(stuck)] = stuck; g.findErr = boom }},
	}
	for _, tc := range cases {
		db, glue := newMemAttempts(), newFakeGlue()
		tc.setup(db, glue)
		_, err := RunFix(context.Background(), db, glue, sampleAction("a2"), t0.Add(time.Hour))
		if !errors.Is(err, boom) {
			t.Fatalf("%s: err = %v", tc.name, err)
		}
	}
}

type racingAttempts struct{ *memAttempts }

func (r *racingAttempts) MoveAttempt(context.Context, store.FixAttempt, string, string) (bool, error) {
	return false, nil
}

func TestRunFixLosesARaceToTakeOverAStuckStart(t *testing.T) {
	db, glue := newMemAttempts(), newFakeGlue()
	db.items[attemptID(stuckAttempt())] = stuckAttempt()
	_, err := RunFix(context.Background(), &racingAttempts{memAttempts: db}, glue, sampleAction("a2"), t0.Add(time.Hour))
	if !errors.Is(err, ErrStartInProgress) || len(glue.args) != 0 {
		t.Fatalf("err = %v", err)
	}
}
