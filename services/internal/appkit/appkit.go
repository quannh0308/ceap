package appkit

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/quannh0308/ceap/services/internal/app"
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
}

func (h Handler) HandleEvent(ctx context.Context, ev app.LambdaEvent) (app.ChannelReply, error) {
	key, err := h.Secrets.GetSecret(ctx, app.SigningKeyName(h.Stage, h.AppID))
	if err != nil {
		return app.ChannelReply{}, fmt.Errorf("read signing key: %w", err)
	}
	body := []byte(ev.Body)
	if !app.VerifySignature(key, body, ev.Headers[app.SignatureHeader]) {
		return FailReply(ErrBadSignature), nil
	}
	var req app.ChannelRequest
	if err := json.Unmarshal(body, &req); err != nil || req.ActionID == "" || !app.AcceptsContract(req.Contract) {
		return FailReply(fmt.Errorf("decode request: %w", app.ErrBadReply)), nil
	}
	return h.Act(ctx, req)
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
