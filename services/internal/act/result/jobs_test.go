package result

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var fixStarted = time.Date(2026, 12, 10, 6, 0, 0, 0, time.UTC)

type fakeJobArgs struct {
	args map[string]string
	err  error
}

func (f fakeJobArgs) ReadRunArguments(context.Context, string, string) (map[string]string, error) {
	return f.args, f.err
}

type memAttempts struct {
	latest  store.FixAttempt
	moved   []store.FixAttempt
	err     error
	moveErr error
}

func (m *memAttempts) LatestAttempt(context.Context, string, string) (store.FixAttempt, bool, error) {
	return m.latest, m.latest.Attempt > 0, m.err
}

func (m *memAttempts) MoveAttempt(_ context.Context, a store.FixAttempt, from, was string) (bool, error) {
	if m.moveErr != nil {
		return false, m.moveErr
	}
	if m.latest.State != from || store.FormatStartedAt(m.latest.StartedAt) != was {
		return false, nil
	}
	m.latest = a
	m.moved = append(m.moved, a)
	return true, nil
}

type memSlots struct {
	days []string
	err  error
}

func (m *memSlots) ReleaseRunningSlot(_ context.Context, day string) error {
	m.days = append(m.days, day)
	return m.err
}

type jobHarness struct {
	*captureHarness
	deps     JobDeps
	attempts *memAttempts
	slots    *memSlots
}

func newJobHarness() *jobHarness {
	h := &jobHarness{captureHarness: newCaptureHarness(), slots: &memSlots{}}
	h.deps.Deps = h.captureHarness.deps
	h.deps.Actions = memActions{"f1": {RunID: "r1", ActionID: "f1", ProgramID: "data-fix", Subject: "2026-01-10", Kind: "fix"}}
	h.attempts = &memAttempts{latest: store.FixAttempt{
		Program: "data-fix", Subject: "2026-01-10", Attempt: 1, ActionID: "f1", JobRunID: "jr_1", State: store.FixRunning, StartedAt: fixStarted,
	}}
	h.deps.Jobs = fakeJobArgs{args: map[string]string{ArgActionID: "f1", ArgRunID: "r1"}}
	h.deps.Attempts, h.deps.Slots = h.attempts, h.slots
	return h
}

func TestCaptureJobStateForEachEndState(t *testing.T) {
	cases := map[string]string{"SUCCEEDED": store.FixSucceeded, "FAILED": store.FixFailed, "TIMEOUT": store.FixFailed, "STOPPED": store.FixFailed}
	for state, want := range cases {
		h := newJobHarness()
		r, err := CaptureJobState(context.Background(), h.deps, GlueStateChange{JobName: "ceap-dev-taxi-load", JobRunID: "jr_1", State: state})
		if err != nil || r.Answer != state || h.attempts.latest.State != want {
			t.Fatalf("%s: result %+v, attempt %+v, err %v", state, r, h.attempts.latest, err)
		}
		if len(h.slots.days) != 1 || h.slots.days[0] != "2026-12-10" {
			t.Fatalf("%s: released %v", state, h.slots.days)
		}
		if len(h.events.events) != 1 || h.events.events[0].JobState != state || h.rows.rows[0].Kind != "fix" {
			t.Fatalf("%s: events %+v", state, h.events.events)
		}
	}
}

func TestCaptureJobStateIsIdempotent(t *testing.T) {
	h := newJobHarness()
	ev := GlueStateChange{JobName: "ceap-dev-taxi-load", JobRunID: "jr_1", State: "FAILED"}
	for range 3 {
		if _, err := CaptureJobState(context.Background(), h.deps, ev); err != nil {
			t.Fatal(err)
		}
	}
	if len(h.slots.days) != 1 || len(h.events.events) != 1 {
		t.Fatalf("released %v, events %d", h.slots.days, len(h.events.events))
	}
}

func TestCaptureJobStateSkips(t *testing.T) {
	h := newJobHarness()
	if r, err := CaptureJobState(context.Background(), h.deps, GlueStateChange{JobRunID: "jr_1", State: "RUNNING"}); err != nil || r.Kind != "" {
		t.Fatalf("running: %+v %v", r, err)
	}
	if r, err := CaptureJobState(context.Background(), h.deps, GlueStateChange{JobRunID: "jr_other", State: "FAILED"}); err != nil || r.Kind != "" {
		t.Fatalf("other run: %+v %v", r, err)
	}
	h.deps.Jobs = fakeJobArgs{args: map[string]string{}}
	if _, err := CaptureJobState(context.Background(), h.deps, GlueStateChange{JobRunID: "jr_1", State: "FAILED"}); !errors.Is(err, ErrNotCeapRun) {
		t.Fatalf("err = %v", err)
	}
}

func TestCaptureJobStateErrors(t *testing.T) {
	ev := GlueStateChange{JobRunID: "jr_1", State: "FAILED"}
	setups := []func(*jobHarness){
		func(h *jobHarness) { h.deps.Jobs = fakeJobArgs{err: errBoom} },
		func(h *jobHarness) {
			h.deps.Jobs = fakeJobArgs{args: map[string]string{ArgActionID: "broken", ArgRunID: "r1"}}
		},
		func(h *jobHarness) { h.attempts.err = errBoom },
		func(h *jobHarness) { h.attempts.moveErr = errBoom },
		func(h *jobHarness) { h.slots.err = errBoom },
		func(h *jobHarness) { h.results.err = errBoom },
	}
	for i, setup := range setups {
		h := newJobHarness()
		setup(h)
		if _, err := CaptureJobState(context.Background(), h.deps, ev); !errors.Is(err, errBoom) {
			t.Fatalf("case %d: err = %v", i, err)
		}
	}
}
