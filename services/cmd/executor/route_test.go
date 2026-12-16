package main

import (
	"context"
	"errors"
	"io/fs"
	"testing"
	"time"

	"github.com/quannh0308/ceap/apps"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type fakeSecrets struct {
	value []byte
	err   error
	asked []string
}

func (f *fakeSecrets) GetSecret(_ context.Context, name string) ([]byte, error) {
	f.asked = append(f.asked, name)
	return f.value, f.err
}

type noDays struct{}

func (noDays) ClaimRouteDay(context.Context, string, string, string, time.Time) (bool, error) {
	return true, nil
}

func stubRouteDeps(t *testing.T, cfg store.ExecutorConfig, cfgErr error) (executeDeps, *noActions) {
	t.Helper()
	deps, _ := buildDeps(t, nil)
	spec, err := fs.ReadFile(app.OpenTemplates(apps.Catalog), "data-fix/program.yaml")
	if err != nil {
		t.Fatal(err)
	}
	actions := &noActions{}
	deps.programs = fakePrograms{spec: string(spec)}
	deps.executors = fakeExecutors{cfg: cfg, err: cfgErr}
	deps.secrets = &fakeSecrets{value: []byte("tok")}
	deps.route = route.Deps{Actions: actions, Days: noDays{}, Events: dropEvents{}, Now: deps.now}
	return deps, actions
}

func TestExecuteRoutesReadsTheConfigAndTheSpec(t *testing.T) {
	cfg := store.ExecutorConfig{Route: &store.RouteConfig{Mode: route.ModeMCP, SecretArn: "ceap/dev/program/data-fix/route", Enabled: true}}
	deps, actions := stubRouteDeps(t, cfg, nil)
	got, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: route.Kind})
	if err != nil || got.(route.Summary).Kind != route.Kind || actions.listed != 1 {
		t.Fatalf("got %+v listed %d err %v", got, actions.listed, err)
	}
	if asked := deps.secrets.(*fakeSecrets).asked; len(asked) != 1 || asked[0] != cfg.Route.SecretArn {
		t.Fatalf("asked %v", asked)
	}
}

func TestExecuteRoutesSkipsAMissingOrDisabledExecutor(t *testing.T) {
	tests := []struct {
		name string
		cfg  store.ExecutorConfig
		err  error
	}{
		{name: "not connected", err: store.ErrExecutorNotConnected},
		{name: "disabled", cfg: store.ExecutorConfig{Route: &store.RouteConfig{Mode: route.ModeWebhook}}},
		{name: "no route", cfg: store.ExecutorConfig{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			deps, actions := stubRouteDeps(t, tc.cfg, tc.err)
			if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: route.Kind}); err != nil || actions.listed != 0 {
				t.Fatalf("listed %d err %v", actions.listed, err)
			}
		})
	}
}

func TestExecuteRoutesReportsErrors(t *testing.T) {
	boom := errors.New("boom")
	deps, _ := stubRouteDeps(t, store.ExecutorConfig{}, boom)
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: route.Kind}); !errors.Is(err, boom) {
		t.Fatalf("config err %v", err)
	}
	cfg := store.ExecutorConfig{Route: &store.RouteConfig{Mode: route.ModeMCP, SecretArn: "s", Enabled: true}}
	deps, _ = stubRouteDeps(t, cfg, nil)
	deps.secrets = &fakeSecrets{err: boom}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: route.Kind}); !errors.Is(err, boom) {
		t.Fatalf("secret err %v", err)
	}
	deps.programs = fakePrograms{spec: catalogSpec(t)}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: runID, Kind: route.Kind}); !errors.Is(err, ErrNoExecutor) {
		t.Fatalf("spec err %v", err)
	}
	if _, err := executeKind(context.Background(), deps, executeInput{RunID: "DRY", Kind: route.Kind}); err == nil {
		t.Fatal("a dry run must not route")
	}
}
