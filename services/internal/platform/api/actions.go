package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/executor/fix"
	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
	"github.com/quannh0308/ceap/services/internal/ingest/dataset"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

func readText(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func toPointer(v string) *string {
	if v == "" {
		return nil
	}
	return &v
}

func convertChannelInput(in *gen.AskChannelRequest) ask.ChannelInput {
	c := ask.ChannelInput{Secret: readText(in.Secret)}
	c.From, c.TopicARN, c.URL = readText(in.From), readText(in.TopicArn), readText(in.Url)
	c.Subject, c.Body = readText(in.Subject), readText(in.Body)
	if in.Contacts != nil {
		c.Contacts = &store.Contacts{Dataset: in.Contacts.Dataset, Key: in.Contacts.Key, Address: in.Contacts.Address}
	}
	return c
}

func buildConnectInput(id string, body *gen.ExecutorConfigRequest) ask.ConnectInput {
	in := ask.ConnectInput{ProgramID: id, Channels: map[string]ask.ChannelInput{}, Approvers: []string{}}
	ch := body.Ask.Channels
	for name, c := range map[string]*gen.AskChannelRequest{"email": ch.Email, "sms": ch.Sms, "push": ch.Push, "webhook": ch.Webhook} {
		if c != nil {
			in.Channels[name] = convertChannelInput(c)
		}
	}
	if body.Ask.Approvers != nil {
		in.Approvers = *body.Ask.Approvers
	}
	return in
}

func convertExecutorConfig(c store.ExecutorConfig) gen.ExecutorConfig {
	out := gen.AskConfig{Channels: map[string]gen.AskChannel{}, Approvers: append([]string{}, c.Approvers...), UpdatedAt: c.UpdatedAt.UTC()}
	for name, ch := range c.Channels {
		g := gen.AskChannel{
			Enabled: ch.Enabled, Reason: ch.Reason, SecretSet: ch.SecretSet, From: toPointer(ch.From), TopicArn: toPointer(ch.TopicARN),
			Url: toPointer(ch.URL), Subject: toPointer(ch.Subject), Body: toPointer(ch.Body),
		}
		if ch.Contacts != nil {
			g.Contacts = &gen.ContactSource{Dataset: ch.Contacts.Dataset, Key: ch.Contacts.Key, Address: ch.Contacts.Address}
		}
		out.Channels[name] = g
	}
	return gen.ExecutorConfig{Ask: &out}
}

func (s *Server) PutProgramActions(ctx context.Context, req gen.PutProgramActionsRequestObject) (gen.PutProgramActionsResponseObject, error) {
	if req.Body == nil || (req.Body.Ask == nil && req.Body.Fix == nil && req.Body.Route == nil && req.Body.Hold == nil) {
		return nil, &dataset.FieldError{Field: "body", Reason: "must set ask, hold, fix or route"}
	}
	out := gen.ExecutorConfig{}
	if req.Body.Ask != nil {
		deps := s.deps.Ask
		deps.Programs, deps.Stage, deps.Now = s.deps.Programs, s.cfg.Stage, s.deps.Now
		cfg, err := ask.ConnectAsk(ctx, deps, buildConnectInput(req.Id, req.Body))
		if err != nil {
			return nil, err
		}
		out = convertExecutorConfig(cfg)
	}
	if err := s.connectFixAndRoute(ctx, req.Id, req.Body, &out); err != nil {
		return nil, err
	}
	return gen.PutProgramActions200JSONResponse(out), nil
}

func (s *Server) GetProgramActions(ctx context.Context, req gen.GetProgramActionsRequestObject) (gen.GetProgramActionsResponseObject, error) {
	if _, err := s.deps.Programs.GetLatestProgram(ctx, req.Id); err != nil {
		return nil, err
	}
	out := gen.ExecutorConfig{}
	for _, kind := range []string{ask.Kind, fix.Kind, route.Kind, hold.Kind} {
		cfg, err := s.deps.Ask.Configs.GetExecutorConfig(ctx, req.Id, kind)
		if errors.Is(err, store.ErrExecutorNotConnected) {
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("read the %s connection of %s: %w", kind, req.Id, err)
		}
		fillExecutorConfig(kind, cfg, &out)
	}
	return gen.GetProgramActions200JSONResponse(out), nil
}

func fillExecutorConfig(kind string, cfg store.ExecutorConfig, out *gen.ExecutorConfig) {
	switch kind {
	case ask.Kind:
		out.Ask = convertExecutorConfig(cfg).Ask
	case fix.Kind:
		if cfg.Fix != nil {
			out.Fix = &gen.FixConfig{Job: cfg.Fix.Job, Enabled: cfg.Fix.Enabled, Reason: cfg.Fix.Reason}
		}
	case route.Kind:
		if cfg.Route != nil {
			out.Route = convertRouteConfig(cfg.Route)
		}
	case hold.Kind:
		ch := cfg.Channels["webhook"]
		out.Hold = &gen.HoldConfig{Url: ch.URL, Enabled: ch.Enabled, Reason: ch.Reason, SecretSet: ch.SecretSet}
	}
}
