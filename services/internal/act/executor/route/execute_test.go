package route

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var routeNow = time.Date(2026, 12, 10, 7, 0, 0, 0, time.UTC)

type fakeActions struct {
	list    []store.Action
	moved   []store.Action
	listErr error
}

func (f *fakeActions) ListRunActions(context.Context, string) ([]store.Action, error) {
	return f.list, f.listErr
}

func (f *fakeActions) MoveAction(_ context.Context, a *store.Action, _ string) (bool, error) {
	f.moved = append(f.moved, *a)
	return true, nil
}

type fakeDays struct {
	claimed map[string]bool
	err     error
}

func (f *fakeDays) ClaimRouteDay(_ context.Context, program, subject, _ string, day time.Time) (bool, error) {
	key := program + subject + day.Format(time.DateOnly)
	if f.err != nil || f.claimed[key] {
		return false, f.err
	}
	f.claimed[key] = true
	return true, nil
}

type fakeEvents struct{ details []executed }

func (f *fakeEvents) Publish(_ context.Context, _ string, d any) error {
	f.details = append(f.details, d.(executed))
	return nil
}

type fakeWebhook struct {
	bodies []Gap
	status int
}

func (f *fakeWebhook) PostWebhook(_ context.Context, _ string, _, body []byte) (int, error) {
	var g Gap
	if err := json.Unmarshal(body, &g); err != nil {
		return 0, err
	}
	f.bodies = append(f.bodies, g)
	return f.status, nil
}

func routeAction(id, subject string) store.Action {
	return store.Action{
		RunID: "r1", ActionID: id, ProgramID: "data-fix", Subject: subject, Kind: Kind, Status: store.StatusAllowed,
		Value: `{"reason":"short","rows":"8","expected_rows":"40"}`,
	}
}

func newRouteDeps(actions *fakeActions, hook *fakeWebhook) (Deps, *fakeEvents) {
	events := &fakeEvents{}
	return Deps{
		Actions: actions, Days: &fakeDays{claimed: map[string]bool{}}, Events: events,
		Senders: Senders{Webhook: hook, Sleep: noSleep}, Now: func() time.Time { return routeNow },
	}, events
}

func TestExecuteRoutesDeliversTheGapFields(t *testing.T) {
	actions := &fakeActions{list: []store.Action{routeAction("a1", "2026-01-05"), {Kind: "fix", Status: store.StatusAllowed}}}
	hook := &fakeWebhook{status: 200}
	deps, events := newRouteDeps(actions, hook)
	sum, err := ExecuteRoutes(context.Background(), deps, store.Run{RunID: "r1"}, Config{Mode: ModeWebhook, URL: "https://x"})
	if err != nil || sum.Executed != 1 || sum.Failed != 0 {
		t.Fatalf("sum %+v err %v", sum, err)
	}
	want := Gap{Program: "data-fix", RunID: "r1", ActionID: "a1", Subject: "2026-01-05", Reason: "short", Rows: "8", ExpectedRows: "40"}
	if len(hook.bodies) != 1 || hook.bodies[0] != want {
		t.Fatalf("bodies %+v", hook.bodies)
	}
	if actions.moved[0].Status != store.StatusExecuted || !events.details[0].Delivered {
		t.Fatalf("moved %+v events %+v", actions.moved, events.details)
	}
}

func TestExecuteRoutesRoutesAGapOncePerDay(t *testing.T) {
	actions := &fakeActions{list: []store.Action{routeAction("a1", "2026-01-05"), routeAction("a2", "2026-01-05")}}
	hook := &fakeWebhook{status: 200}
	deps, _ := newRouteDeps(actions, hook)
	sum, err := ExecuteRoutes(context.Background(), deps, store.Run{RunID: "r1"}, Config{Mode: ModeWebhook})
	if err != nil || sum.Executed != 1 || sum.Skipped != 1 || len(hook.bodies) != 1 {
		t.Fatalf("sum %+v err %v bodies %d", sum, err, len(hook.bodies))
	}
	if actions.moved[1].Status != store.StatusDeferred || actions.moved[1].Reason != ReasonRoutedToday {
		t.Fatalf("second %+v", actions.moved[1])
	}
	deps.Now = func() time.Time { return routeNow.Add(24 * time.Hour) }
	actions.list = actions.list[1:]
	if sum, _ := ExecuteRoutes(context.Background(), deps, store.Run{RunID: "r2"}, Config{Mode: ModeWebhook}); sum.Executed != 1 {
		t.Fatalf("next day %+v", sum)
	}
}

func TestExecuteRoutesMarksFailures(t *testing.T) {
	tests := []struct {
		name   string
		cfg    Config
		reason string
	}{
		{name: "webhook down", cfg: Config{Mode: ModeWebhook}, reason: ReasonFailed},
		{name: "tool not allowed", cfg: Config{Mode: ModeMCP, Tool: "delete_repo", AllowedTools: []string{"create_issue"}}, reason: "tool_not_allowed"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			actions := &fakeActions{list: []store.Action{routeAction("a1", "2026-01-05")}}
			deps, events := newRouteDeps(actions, &fakeWebhook{status: 500})
			sum, err := ExecuteRoutes(context.Background(), deps, store.Run{RunID: "r1"}, tc.cfg)
			if err != nil || sum.Failed != 1 {
				t.Fatalf("sum %+v err %v", sum, err)
			}
			if actions.moved[0].Reason != tc.reason || events.details[0].Delivered {
				t.Fatalf("moved %+v", actions.moved[0])
			}
		})
	}
}

func TestExecuteRoutesReportsStoreErrors(t *testing.T) {
	boom := errors.New("boom")
	deps, _ := newRouteDeps(&fakeActions{listErr: boom}, &fakeWebhook{})
	if _, err := ExecuteRoutes(context.Background(), deps, store.Run{RunID: "r1"}, Config{}); !errors.Is(err, boom) {
		t.Fatalf("err %v", err)
	}
	deps, _ = newRouteDeps(&fakeActions{list: []store.Action{routeAction("a1", "s")}}, &fakeWebhook{})
	deps.Days = &fakeDays{err: boom}
	if sum, _ := ExecuteRoutes(context.Background(), deps, store.Run{RunID: "r1"}, Config{}); sum.Failed != 1 {
		t.Fatalf("sum %+v", sum)
	}
}

func TestBuildGapKeepsAPlainDetailAsTheReason(t *testing.T) {
	g := BuildGap(store.Action{Subject: "s", Value: "missing"})
	if g.Reason != "missing" || g.Rows != "" {
		t.Fatalf("gap %+v", g)
	}
}
