package api

import (
	"context"

	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func buildRouteInput(id string, in *gen.RouteConfigRequest) route.ConnectInput {
	out := route.ConnectInput{ProgramID: id, Mode: string(in.Mode), URL: readText(in.Url), Secret: readText(in.Secret)}
	if in.AllowedTools != nil {
		out.AllowedTools = *in.AllowedTools
	}
	if in.Server != nil {
		out.ServerName, out.ServerURL = in.Server.Name, in.Server.Url
		if in.Server.Secret != nil {
			out.Secret = *in.Server.Secret
		}
	}
	return out
}

func convertRouteConfig(r *store.RouteConfig) *gen.RouteConfig {
	out := &gen.RouteConfig{Mode: r.Mode, Enabled: r.Enabled, Reason: r.Reason, SecretSet: r.SecretArn != "", Url: toPointer(r.URL)}
	if r.ServerURL != "" {
		out.Server = &gen.McpServer{Name: r.ServerName, Url: r.ServerURL}
	}
	if r.AllowedTools != nil {
		tools := append([]string{}, r.AllowedTools...)
		out.AllowedTools = &tools
	}
	test := gen.RouteTest{Ok: r.Enabled}
	if r.Mode == route.ModeMCP {
		test.Tools = &r.Tools
	}
	out.Test = &test
	return out
}

func (s *Server) connectFixAndRoute(ctx context.Context, id string, body *gen.ExecutorConfigRequest, out *gen.ExecutorConfig) error {
	if body.Fix != nil {
		deps := s.deps.Fix
		deps.Programs, deps.Stage, deps.Now = s.deps.Programs, s.cfg.Stage, s.deps.Now
		cfg, err := fix.ConnectFix(ctx, deps, id, body.Fix.Job)
		if err != nil {
			return err
		}
		out.Fix = &gen.FixConfig{Job: cfg.Fix.Job, Enabled: cfg.Fix.Enabled, Reason: cfg.Fix.Reason}
	}
	if body.Route != nil {
		deps := s.deps.Route
		deps.Programs, deps.Stage, deps.Now = s.deps.Programs, s.cfg.Stage, s.deps.Now
		cfg, err := route.ConnectRoute(ctx, deps, buildRouteInput(id, body.Route))
		if err != nil {
			return err
		}
		out.Route = convertRouteConfig(cfg.Route)
	}
	return s.connectHold(ctx, id, body.Hold, out)
}

func (s *Server) connectHold(ctx context.Context, id string, in *gen.HoldConfigRequest, out *gen.ExecutorConfig) error {
	if in == nil {
		return nil
	}
	deps := s.deps.Hold
	deps.Programs, deps.Stage, deps.Now = s.deps.Programs, s.cfg.Stage, s.deps.Now
	cfg, err := hold.ConnectHold(ctx, deps, hold.ConnectInput{ProgramID: id, URL: in.Url, Secret: readText(in.Secret)})
	if err != nil {
		return err
	}
	ch := cfg.Channels["webhook"]
	out.Hold = &gen.HoldConfig{Url: ch.URL, Enabled: ch.Enabled, Reason: ch.Reason, SecretSet: ch.SecretSet}
	return nil
}
