package appkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/obs"
)

var (
	ErrHostNotAllowed = errors.New("the host is not in the app's network allow list")
	ErrBadSignature   = errors.New("the request signature does not match")
)

type SecretReader interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

type Act func(ctx context.Context, req app.ChannelRequest) (app.ChannelReply, error)

type Handler struct {
	Secrets SecretReader
	Stage   string
	AppID   string
	Act     Act
	Keys    KeyStore
	Now     func() time.Time
}

func (h Handler) HandleEvent(ctx context.Context, ev app.LambdaEvent) (app.ChannelReply, error) {
	ctx = traceEvent(ctx, ev)
	if err := verifyEvent(ctx, h.Secrets, app.SigningKeyName(h.Stage, h.AppID), ev); err != nil {
		return SettleSignature(err)
	}
	var req app.ChannelRequest
	if err := json.Unmarshal([]byte(ev.Body), &req); err != nil || req.ActionID == "" || !app.AcceptsContract(req.Contract) {
		return FailReply(fmt.Errorf("decode request: %w", app.ErrBadReply)), nil
	}
	if h.Keys == nil {
		return h.Act(ctx, req)
	}
	return ActOnce(ctx, h.Keys, h.Now(), resolveKey(req, ev), func() (app.ChannelReply, error) { return h.Act(ctx, req) })
}

func traceEvent(ctx context.Context, ev app.LambdaEvent) context.Context {
	trace := ev.Headers[obs.TraceHeader]
	if trace == "" {
		return ctx
	}
	ctx = obs.WithTrace(ctx, trace)
	slog.InfoContext(ctx, "app call received")
	return ctx
}

func resolveKey(req app.ChannelRequest, ev app.LambdaEvent) string {
	switch {
	case req.IdempotencyKey != "":
		return req.IdempotencyKey
	case ev.Headers[app.KeyHeader] != "":
		return ev.Headers[app.KeyHeader]
	}
	return app.IdempotencyKey(req.ActionID, 1)
}

type Fetch func(ctx context.Context, req app.ConnectorRequest) (app.ChannelReply, error)

type ConnectorHandler struct {
	Secrets SecretReader
	Stage   string
	AppID   string
	Fetch   Fetch
	// Handoff marks a connector that names a source and uploads nothing, so its request has no upload target.
	Handoff bool
}

func (h ConnectorHandler) HandleEvent(ctx context.Context, ev app.LambdaEvent) (app.ChannelReply, error) {
	ctx = traceEvent(ctx, ev)
	if err := verifyEvent(ctx, h.Secrets, app.SigningKeyName(h.Stage, h.AppID), ev); err != nil {
		return SettleSignature(err)
	}
	var req app.ConnectorRequest
	if err := json.Unmarshal([]byte(ev.Body), &req); err != nil || req.RunID == "" || (req.Upload.URL == "" && !h.Handoff) || !app.AcceptsContract(req.Contract) {
		return FailReply(fmt.Errorf("decode connector request: %w", app.ErrBadReply)), nil
	}
	return h.Fetch(ctx, req)
}

func verifyEvent(ctx context.Context, secrets SecretReader, keyName string, ev app.LambdaEvent) error {
	key, err := secrets.GetSecret(ctx, keyName)
	if err != nil {
		return fmt.Errorf("read signing key: %w", err)
	}
	if !app.VerifySignature(key, []byte(ev.Body), ev.Headers[app.SignatureHeader]) {
		return ErrBadSignature
	}
	return nil
}

func SettleSignature(err error) (app.ChannelReply, error) {
	if errors.Is(err, ErrBadSignature) {
		return FailReply(err), nil
	}
	return app.ChannelReply{}, err
}

func SecretName(stage, appID, key string) string {
	return "ceap/" + stage + "/app/" + appID + "/" + key
}

func FailReply(err error) app.ChannelReply {
	result, _ := json.Marshal(map[string]string{"error": err.Error()})
	return app.ChannelReply{Contract: app.Contract, Status: app.StatusFailed, Result: result}
}

func SentReply(result any) (app.ChannelReply, error) {
	raw, err := json.Marshal(result)
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("encode result: %w", err)
	}
	return app.ChannelReply{Contract: app.Contract, Status: app.StatusSent, Result: raw}, nil
}

func ParseHosts(list string) []string {
	var hosts []string
	for h := range strings.SplitSeq(list, ",") {
		if h = strings.TrimSpace(h); h != "" {
			hosts = append(hosts, h)
		}
	}
	return hosts
}

type allowList struct {
	base  http.RoundTripper
	hosts []string
}

func AllowHosts(base http.RoundTripper, hosts []string) http.RoundTripper {
	return allowList{base: base, hosts: hosts}
}

func (a allowList) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Scheme != "https" || !slices.Contains(a.hosts, req.URL.Hostname()) {
		return nil, fmt.Errorf("%s: %w", req.URL.Host, ErrHostNotAllowed)
	}
	return a.base.RoundTrip(req)
}

func CheckStatus(resp *http.Response, what string) error {
	switch {
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= http.StatusInternalServerError:
		return fmt.Errorf("%s: status %d: %w", what, resp.StatusCode, app.ErrTransient)
	case resp.StatusCode >= http.StatusBadRequest:
		return fmt.Errorf("%s: status %d", what, resp.StatusCode)
	}
	return nil
}

func SettleError(err error) (app.ChannelReply, error) {
	if errors.Is(err, app.ErrTransient) {
		return app.ChannelReply{}, err
	}
	return FailReply(err), nil
}
