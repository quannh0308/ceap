package main

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/executor/appcall"
	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type slackInstalls struct{}

func (slackInstalls) ListInstalls(context.Context) ([]store.Install, error) {
	return []store.Install{{AppID: "slack-ask", Runtime: app.RuntimeLambda}}, nil
}

type sentApp struct{ calls int }

func (s *sentApp) InvokeApp(context.Context, app.Target, app.SignedCall) ([]byte, error) {
	s.calls++
	return []byte(`{"status":"sent"}`), nil
}

type oneAsk struct{ moved int }

func (o *oneAsk) ListRunActions(context.Context, string) ([]store.Action, error) {
	return []store.Action{{RunID: runID, ActionID: "a1", Kind: "ask", Status: store.StatusAllowed}}, nil
}

func (o *oneAsk) MoveAction(context.Context, *store.Action, string) (bool, error) {
	o.moved++
	return true, nil
}

func buildAppChannelDeps(t *testing.T, channel string) (executeDeps, *sentApp) {
	t.Helper()
	deps, _ := buildDeps(t, nil)
	deps.programs = fakePrograms{spec: strings.Replace(catalogSpec(t), "channel: webhook", "channel: "+channel, 1)}
	inv := &sentApp{}
	deps.apps = appcall.Deps{
		Actions: &oneAsk{}, Installs: slackInstalls{}, Secrets: &fakeSecrets{value: []byte("k")}, Invoker: inv, Events: dropEvents{},
		Stage: "dev", Sleep: func(context.Context, time.Duration) error { return nil }, Now: deps.now,
	}
	return deps, inv
}

func TestExecuteKindDispatchesAnAppChannel(t *testing.T) {
	deps, inv := buildAppChannelDeps(t, "app:slack-ask/slack")
	got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask"})
	sum, ok := got.(appcall.Summary)
	if err != nil || !ok || sum.Executed != 1 || inv.calls != 1 || sum.App != "slack-ask/slack" {
		t.Fatalf("got %+v err %v calls %d", got, err, inv.calls)
	}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: "DRY", Kind: "ask"}); err == nil || inv.calls != 1 {
		t.Fatal("a dry run must not call the app")
	}
}

func TestExecuteKindKeepsBuiltInChannels(t *testing.T) {
	deps, inv := buildAppChannelDeps(t, "webhook")
	got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask"})
	if _, isAsk := got.(ask.Summary); err != nil || !isAsk || inv.calls != 0 {
		t.Fatalf("got %+v err %v", got, err)
	}
	got, err = executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "fix"})
	if _, isApp := got.(appcall.Summary); isApp || inv.calls != 0 {
		t.Fatalf("fix: got %+v err %v", got, err)
	}
}

func TestExecuteKindReportsProgramErrorsForApps(t *testing.T) {
	deps, _ := buildAppChannelDeps(t, "app:slack-ask/slack")
	deps.runs = fakeRuns{runID: store.Run{RunID: runID, ProgramID: "other", Mode: store.ModeLive}}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: "ask"}); !errors.Is(err, program.ErrProgramNotFound) {
		t.Fatalf("err %v", err)
	}
}
