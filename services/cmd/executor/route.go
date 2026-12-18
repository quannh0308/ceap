package main

import (
	"context"
	"errors"

	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type secretReader interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

// guidanceKind is a guidance program's action: its executor is the route kind, which sends the zone and hour list to
// the owner's system through the program's route connection.
const guidanceKind = "guidance"

func executeRoutes(ctx context.Context, deps executeDeps, in executeInput) (route.Summary, error) {
	run, err := readLiveRun(ctx, deps.runs, in.RunID)
	if err != nil {
		return route.Summary{}, err
	}
	kind := route.Kind
	if in.Kind == guidanceKind {
		kind = guidanceKind
	}
	empty := route.Summary{RunID: run.RunID, Kind: kind}
	cfg, err := deps.executors.GetExecutorConfig(ctx, run.ProgramID, route.Kind)
	if errors.Is(err, store.ErrExecutorNotConnected) {
		return empty, nil
	}
	if err != nil {
		return route.Summary{}, err
	}
	if cfg.Route == nil || !cfg.Route.Enabled {
		return empty, nil
	}
	spec, err := readProgramAction(ctx, deps.programs, run, kind)
	if err != nil {
		return route.Summary{}, err
	}
	rc, err := buildRouteConfig(ctx, deps.secrets, *cfg.Route, spec.Tool, spec.Arguments)
	if err != nil {
		return route.Summary{}, err
	}
	return route.ExecuteRoutes(ctx, deps.route, run, rc)
}

func buildRouteConfig(ctx context.Context, secrets secretReader, r store.RouteConfig, tool string, args map[string]string) (route.Config, error) {
	var secret []byte
	if r.SecretArn != "" {
		var err error
		if secret, err = secrets.GetSecret(ctx, r.SecretArn); err != nil {
			return route.Config{}, err
		}
	}
	return route.Config{
		Mode: r.Mode, URL: r.URL, Secret: secret, Tool: tool, Arguments: args, AllowedTools: r.AllowedTools,
		Server: route.Server{Name: r.ServerName, URL: r.ServerURL, Token: string(secret)},
	}, nil
}
