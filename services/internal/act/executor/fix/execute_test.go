package fix

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memActions struct {
	actions []store.Action
	moved   []store.Action
	listErr error
	moveErr error
}

func (m *memActions) ListRunActions(context.Context, string) ([]store.Action, error) {
	return m.actions, m.listErr
}

func (m *memActions) MoveAction(_ context.Context, a *store.Action, _ string) (bool, error) {
	m.moved = append(m.moved, *a)
	return m.moveErr == nil, m.moveErr
}

type latestAttempts struct {
	*memAttempts
	latest    store.FixAttempt
	found     bool
	latestErr error
}

func (l *latestAttempts) LatestAttempt(context.Context, string, string) (store.FixAttempt, bool, error) {
	return l.latest, l.found, l.latestErr
}

type memEvents struct {
	details []any
	err     error
}

func (m *memEvents) Publish(_ context.Context, _ string, detail any) error {
	m.details = append(m.details, detail)
	return m.err
}

func fixSpec() program.Action {
	return program.Action{Kind: Kind, Job: "ceap-{{stage}}-taxi-load", Arguments: map[string]string{"--partition_day": "{{subject}}"}}
}

func fixDeps(actions *memActions, attempts *latestAttempts, glue *fakeGlue, events *memEvents) Deps {
	return Deps{Actions: actions, Attempts: attempts, Jobs: glue, Events: events, Stage: "dev", Now: func() time.Time { return t0 }}
}

func TestExecuteFixesStartsAllowedFixesOnly(t *testing.T) {
	actions := &memActions{actions: []store.Action{
		{RunID: "r1", ActionID: "a1", ProgramID: "data-fix", Subject: "2026-01-10", Kind: Kind, Status: store.StatusAllowed},
		{RunID: "r1", ActionID: "a2", ProgramID: "data-fix", Subject: "2026-01-05", Kind: "route", Status: store.StatusAllowed},
		{RunID: "r1", ActionID: "a3", ProgramID: "data-fix", Subject: "2026-01-06", Kind: Kind, Status: store.StatusDeferred},
	}}
	attempts, glue, events := &latestAttempts{memAttempts: newMemAttempts()}, newFakeGlue(), &memEvents{}
	sum, err := ExecuteFixes(context.Background(), fixDeps(actions, attempts, glue, events), store.Run{RunID: "r1"}, fixSpec())
	if err != nil || sum.Executed != 1 || sum.Failed != 0 {
		t.Fatalf("sum = %+v, err %v", sum, err)
	}
	if len(glue.args) != 1 || glue.runs["ceap-dev-taxi-load/a1"] == nil {
		t.Fatalf("runs = %v", glue.runs)
	}
	if m := actions.moved[0]; m.Status != StatusRunning || m.Value != "jr_1" || m.Attempts != 1 {
		t.Fatalf("moved = %+v", m)
	}
	if d := events.details[0].(executed); d.JobRunID != "jr_1" || d.Kind != Kind {
		t.Fatalf("event = %+v", d)
	}
}

func TestNextAttempt(t *testing.T) {
	cases := []struct {
		latest store.FixAttempt
		found  bool
		want   int
	}{
		{store.FixAttempt{}, false, 1},
		{store.FixAttempt{Attempt: 1, State: store.FixRunning}, true, 1},
		{store.FixAttempt{Attempt: 1, State: store.FixFailed}, true, 2},
		{store.FixAttempt{Attempt: 2, State: store.FixSucceeded}, true, 3},
	}
	for _, tc := range cases {
		if got := NextAttempt(tc.latest, tc.found); got != tc.want {
			t.Fatalf("%+v: got %d", tc.latest, got)
		}
	}
}

func TestExecuteFixesCountsFailures(t *testing.T) {
	boom := errors.New("boom")
	allowed := []store.Action{{RunID: "r1", ActionID: "a1", ProgramID: "data-fix", Subject: "d", Kind: Kind, Status: store.StatusAllowed}}
	cases := []func(*memActions, *latestAttempts, *fakeGlue, *memEvents){
		func(_ *memActions, l *latestAttempts, _ *fakeGlue, _ *memEvents) { l.latestErr = boom },
		func(_ *memActions, _ *latestAttempts, g *fakeGlue, _ *memEvents) { g.startErr = boom },
		func(m *memActions, _ *latestAttempts, _ *fakeGlue, _ *memEvents) { m.moveErr = boom },
		func(_ *memActions, _ *latestAttempts, _ *fakeGlue, e *memEvents) { e.err = boom },
	}
	for i, setup := range cases {
		actions, attempts, glue, events := &memActions{actions: allowed}, &latestAttempts{memAttempts: newMemAttempts()}, newFakeGlue(), &memEvents{}
		setup(actions, attempts, glue, events)
		sum, err := ExecuteFixes(context.Background(), fixDeps(actions, attempts, glue, events), store.Run{RunID: "r1"}, fixSpec())
		if err != nil || sum.Failed != 1 {
			t.Fatalf("case %d: sum %+v, err %v", i, sum, err)
		}
	}
	_, err := ExecuteFixes(context.Background(), fixDeps(&memActions{listErr: boom}, nil, nil, nil), store.Run{RunID: "r1"}, fixSpec())
	if !errors.Is(err, boom) {
		t.Fatalf("err = %v", err)
	}
}

type unitOwners map[string]string

func (u unitOwners) GetOwner(_ context.Context, kind, id string) (org.Owner, bool, error) {
	unit, ok := u[kind+"|"+id]
	return org.Owner{Kind: kind, ID: id, Unit: unit}, ok, nil
}

func TestAFixJobCarriesTheProgramUnit(t *testing.T) {
	actions := &memActions{actions: []store.Action{{RunID: "r1", ActionID: "a1", ProgramID: "data-fix", Subject: "2026-01-10", Kind: Kind, Status: store.StatusAllowed}}}
	attempts, glue, events := &latestAttempts{memAttempts: newMemAttempts()}, newFakeGlue(), &memEvents{}
	deps := fixDeps(actions, attempts, glue, events)
	deps.Owners = unitOwners{"program|data-fix": "u_care"}
	if _, err := ExecuteFixes(context.Background(), deps, store.Run{RunID: "r1"}, fixSpec()); err != nil {
		t.Fatal(err)
	}
	if got := glue.args[0][UnitArg]; got != "u_care" {
		t.Fatalf("--unit = %q, args %v", got, glue.args)
	}
}
