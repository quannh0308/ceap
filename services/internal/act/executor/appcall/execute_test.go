package appcall

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memActions struct {
	items   map[string]store.Action
	moves   int
	listErr error
	moveErr error
}

func (m *memActions) ListRunActions(context.Context, string) ([]store.Action, error) {
	out := []store.Action{}
	for _, id := range []string{"a1", "a2", "h1"} {
		if a, ok := m.items[id]; ok {
			out = append(out, a)
		}
	}
	return out, m.listErr
}

func (m *memActions) MoveAction(_ context.Context, a *store.Action, from string) (bool, error) {
	if m.moveErr != nil {
		return false, m.moveErr
	}
	if m.items[a.ActionID].Status != from {
		return false, nil
	}
	m.items[a.ActionID] = *a
	m.moves++
	return true, nil
}

type installs struct {
	list []store.Install
	err  error
}

func (i installs) ListInstalls(context.Context) ([]store.Install, error) { return i.list, i.err }

type secrets struct{ err error }

func (s secrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	return []byte(name), s.err
}

type events struct{ got []executed }

func (e *events) Publish(_ context.Context, _ string, detail any) error {
	e.got = append(e.got, detail.(executed))
	return nil
}

type appFake struct {
	replies []string
	calls   []app.SignedCall
	targets []app.Target
}

func (f *appFake) InvokeApp(_ context.Context, target app.Target, call app.SignedCall) ([]byte, error) {
	f.calls, f.targets = append(f.calls, call), append(f.targets, target)
	r := f.replies[(len(f.calls)-1)%len(f.replies)]
	if r == "" {
		return nil, app.ErrTransient
	}
	return []byte(r), nil
}

var run = store.Run{RunID: "r1", ProgramID: "catalog-fill", Mode: store.ModeLive, ApprovedBy: "sub-mia"}

func newActions() *memActions {
	return &memActions{items: map[string]store.Action{
		"a1": {RunID: "r1", ActionID: "a1", ProgramID: "catalog-fill", Kind: "ask", Status: store.StatusAllowed, Subject: "s1"},
		"a2": {RunID: "r1", ActionID: "a2", ProgramID: "catalog-fill", Kind: "ask", Status: store.StatusDeferred},
		"h1": {RunID: "r1", ActionID: "h1", ProgramID: "catalog-fill", Kind: "hold", Status: store.StatusAllowed},
	}}
}

func newDeps(acts *memActions, inv app.Invoker, ev *events) Deps {
	return Deps{
		Actions: acts, Installs: installs{list: []store.Install{{AppID: "slack-ask", Runtime: app.RuntimeLambda}}}, Secrets: secrets{},
		Invoker: inv, Events: ev, Stage: "dev", Sleep: func(context.Context, time.Duration) error { return nil },
		Now: func() time.Time { return time.Unix(0, 0) },
	}
}

var slackCall = Call{Kind: "ask", Ref: "app:slack-ask/slack", Config: map[string]string{"channel": "#c"}}

func TestExecuteAppActionsCallsTheAppOnlyForAllowedActionsOfTheKind(t *testing.T) {
	acts, ev, inv := newActions(), &events{}, &appFake{replies: []string{`{"status":"sent"}`}}
	sum, err := ExecuteAppActions(context.Background(), newDeps(acts, inv, ev), run, slackCall)
	if err != nil || sum.Executed != 1 || sum.Failed != 0 || len(inv.calls) != 1 {
		t.Fatalf("sum %+v calls %d err %v", sum, len(inv.calls), err)
	}
	if inv.targets[0] != (app.Target{Runtime: app.TargetLambda, Name: "ceap-dev-app-slack-ask"}) {
		t.Fatalf("target %+v", inv.targets[0])
	}
	if !app.VerifySignature([]byte("ceap/dev/app/slack-ask/signing-key"), inv.calls[0].Body, inv.calls[0].Signature) {
		t.Fatal("signed with the wrong key")
	}
	var req app.ChannelRequest
	if err := json.Unmarshal(inv.calls[0].Body, &req); err != nil || req.ActionID != "a1" || req.IdempotencyKey != "ceap:a1:1" || inv.calls[0].Key != req.IdempotencyKey || req.Gap["subject"] != "s1" || req.Config["channel"] != "#c" {
		t.Fatalf("request %+v %v", req, err)
	}
	if acts.items["a1"].Status != store.StatusExecuted || len(ev.got) != 1 || ev.got[0].Channel != slackCall.Ref || acts.items["h1"].Status != store.StatusAllowed {
		t.Fatalf("items %+v events %+v", acts.items, ev.got)
	}
}

func TestExecuteAppActionsUsesTheExternalEndpoint(t *testing.T) {
	acts, inv := newActions(), &appFake{replies: []string{`{"status":"filled"}`}}
	deps := newDeps(acts, inv, &events{})
	deps.Installs = installs{list: []store.Install{{AppID: "slack-ask", Runtime: app.RuntimeExternal, Target: "https://apps.example.com/slack"}}}
	if _, err := ExecuteAppActions(context.Background(), deps, run, slackCall); err != nil {
		t.Fatal(err)
	}
	if inv.targets[0] != (app.Target{Runtime: app.TargetHTTPS, Name: "https://apps.example.com/slack"}) {
		t.Fatalf("target %+v", inv.targets[0])
	}
}

func TestExecuteAppActionsFailsActionsWithReasons(t *testing.T) {
	cases := map[string]struct {
		replies []string
		inst    []store.Install
		want    string
	}{
		"not installed": {replies: []string{`{"status":"sent"}`}, want: ReasonNotInstalled},
		"no answer":     {replies: []string{""}, inst: []store.Install{{AppID: "slack-ask"}}, want: ReasonNoAnswer},
		"bad reply":     {replies: []string{`{"status":"nope"}`}, inst: []store.Install{{AppID: "slack-ask"}}, want: ReasonBadReply},
		"app failed":    {replies: []string{`{"status":"failed"}`}, inst: []store.Install{{AppID: "slack-ask"}}, want: ReasonAppFailed},
	}
	for name, c := range cases {
		acts := newActions()
		deps := newDeps(acts, &appFake{replies: c.replies}, &events{})
		deps.Installs = installs{list: c.inst}
		sum, err := ExecuteAppActions(context.Background(), deps, run, slackCall)
		if err != nil || sum.Failed != 1 || acts.items["a1"].Reason != c.want {
			t.Errorf("%s: sum %+v reason %q err %v", name, sum, acts.items["a1"].Reason, err)
		}
	}
}

func TestExecuteAppActionsReportsStoreErrors(t *testing.T) {
	boom := errors.New("boom")
	inv := &appFake{replies: []string{`{"status":"sent"}`}}
	cases := map[string]func(*Deps, *memActions){
		"list":    func(_ *Deps, a *memActions) { a.listErr = boom },
		"move":    func(_ *Deps, a *memActions) { a.moveErr = boom },
		"install": func(d *Deps, _ *memActions) { d.Installs = installs{err: boom} },
		"secret":  func(d *Deps, _ *memActions) { d.Secrets = secrets{err: boom} },
	}
	for name, mutate := range cases {
		acts := newActions()
		deps := newDeps(acts, inv, &events{})
		mutate(&deps, acts)
		if _, err := ExecuteAppActions(context.Background(), deps, run, slackCall); !errors.Is(err, boom) {
			t.Errorf("%s: err %v", name, err)
		}
	}
	if _, err := ExecuteAppActions(context.Background(), newDeps(newActions(), inv, &events{}), run, Call{Kind: "ask", Ref: "app:x"}); err == nil {
		t.Fatal("bad ref accepted")
	}
}

func TestOneResultPerActionUnderRetries(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		replies := rapid.SliceOfN(rapid.SampledFrom([]string{"", `{"status":"sent"}`, `{"status":"failed"}`}), 1, 8).Draw(t, "replies")
		invocations := rapid.IntRange(1, 4).Draw(t, "invocations")
		acts, ev := newActions(), &events{}
		deps := newDeps(acts, &appFake{replies: replies}, ev)
		for range invocations {
			if _, err := ExecuteAppActions(context.Background(), deps, run, slackCall); err != nil {
				t.Fatal(err)
			}
		}
		if acts.moves != 1 || len(ev.got) != 1 || ev.got[0].ActionID != "a1" {
			t.Fatalf("moves %d events %+v", acts.moves, ev.got)
		}
	})
}

func TestExecuteAppActionsAddsAnswerLinksToAsks(t *testing.T) {
	acts, inv := newActions(), &appFake{replies: []string{`{"status":"sent"}`}}
	deps := newDeps(acts, inv, &events{})
	deps.Links = func(store.Action) (string, string, error) {
		return "https://api/answer?token=t", "https://api/answer?token=t&stop=1", nil
	}
	if _, err := ExecuteAppActions(context.Background(), deps, run, slackCall); err != nil {
		t.Fatal(err)
	}
	var req app.ChannelRequest
	if err := json.Unmarshal(inv.calls[0].Body, &req); err != nil || req.Gap["answerUrl"] != "https://api/answer?token=t" {
		t.Fatalf("request %+v %v", req, err)
	}
	acts = newActions()
	deps = newDeps(acts, inv, &events{})
	deps.Links = func(store.Action) (string, string, error) { return "", "", errors.New("not https") }
	if sum, err := ExecuteAppActions(context.Background(), deps, run, slackCall); err != nil || sum.Failed != 1 {
		t.Fatalf("sum %+v err %v", sum, err)
	}
}
