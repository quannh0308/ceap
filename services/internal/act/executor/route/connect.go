package route

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var ErrBadRoute = errors.New("invalid_executor_config")

type Secrets interface {
	PutSecret(ctx context.Context, name string, value []byte) error
}

type ConfigWriter interface {
	PutExecutorConfig(ctx context.Context, c store.ExecutorConfig) error
}

type ConnectDeps struct {
	Programs program.Store
	Configs  ConfigWriter
	Secrets  Secrets
	Senders  Senders
	Stage    string
	Now      func() time.Time
}

type ConnectInput struct {
	ProgramID, Mode, URL, ServerName, ServerURL, Secret string
	AllowedTools                                        []string
}

func SecretName(stage, programID string) string {
	return fmt.Sprintf("ceap/%s/program/%s/route", stage, programID)
}

func ConnectRoute(ctx context.Context, deps ConnectDeps, in ConnectInput) (store.ExecutorConfig, error) {
	if _, err := deps.Programs.GetLatestProgram(ctx, in.ProgramID); err != nil {
		return store.ExecutorConfig{}, err
	}
	if in.Mode != ModeWebhook && in.Mode != ModeMCP {
		return store.ExecutorConfig{}, fmt.Errorf("route.mode %q: %w", in.Mode, ErrBadRoute)
	}
	r := &store.RouteConfig{Mode: in.Mode, URL: in.URL, ServerName: in.ServerName, ServerURL: in.ServerURL, AllowedTools: in.AllowedTools}
	if in.Secret != "" {
		r.SecretArn = SecretName(deps.Stage, in.ProgramID)
		if err := deps.Secrets.PutSecret(ctx, r.SecretArn, []byte(in.Secret)); err != nil {
			return store.ExecutorConfig{}, err
		}
	}
	tools, err := testRoute(ctx, deps.Senders, in)
	r.Enabled, r.Tools = err == nil, tools
	if err != nil {
		r.Reason = err.Error()
	}
	cfg := store.ExecutorConfig{ProgramID: in.ProgramID, Kind: Kind, Route: r, UpdatedAt: deps.Now().UTC().Truncate(time.Second)}
	return cfg, deps.Configs.PutExecutorConfig(ctx, cfg)
}

func testRoute(ctx context.Context, s Senders, in ConnectInput) (int, error) {
	if in.Mode == ModeWebhook {
		return 0, postGap(ctx, s.Webhook, Config{URL: in.URL, Secret: []byte(in.Secret)}, []byte(`{"test":true}`))
	}
	names, err := s.Tools.ListTools(ctx, Server{Name: in.ServerName, URL: in.ServerURL, Token: in.Secret})
	return len(names), err
}
