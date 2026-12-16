package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/go-cmp/cmp"

	"github.com/quannh0308/ceap/services/internal/act/executor/ask"
	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type memExecutors struct {
	stored map[string]store.ExecutorConfig
}

func (m *memExecutors) PutExecutorConfig(_ context.Context, c store.ExecutorConfig) error {
	m.stored[c.ProgramID] = c
	return nil
}

func (m *memExecutors) GetExecutorConfig(_ context.Context, id, _ string) (store.ExecutorConfig, error) {
	c, ok := m.stored[id]
	if !ok {
		return store.ExecutorConfig{}, store.ErrExecutorNotConnected
	}
	return c, nil
}

type pool map[string]string

func (p pool) LookupUser(_ context.Context, name string) (string, error) {
	if id, ok := p[name]; ok {
		return id, nil
	}
	return "", ask.ErrUserNotFound
}

type memSecrets map[string][]byte

func (m memSecrets) PutSecret(_ context.Context, name string, v []byte) error {
	m[name] = v
	return nil
}

func (m memSecrets) GetSecret(_ context.Context, name string) ([]byte, error) { return m[name], nil }

type okChecker struct{}

func (okChecker) CheckEmailIdentity(context.Context, string) error { return nil }

func (okChecker) CheckTopic(context.Context, string) error { return errors.New("no such topic") }

type okSender struct{}

func (okSender) SendEmail(context.Context, ask.EmailMessage) (string, error) { return "m", nil }

func (okSender) PublishSMS(context.Context, string, string) (string, error) { return "m", nil }

func (okSender) PostWebhook(context.Context, string, []byte, []byte) (int, error) {
	return http.StatusOK, nil
}

func actionDeps() (Deps, memSecrets) {
	secrets := memSecrets{}
	st := &memPrograms{versions: []program.Version{{ID: "review-request", Version: 1}}}
	deps := Deps{Programs: st, Ask: ask.ConnectDeps{
		Configs: &memExecutors{stored: map[string]store.ExecutorConfig{}}, Directory: pool{"mia": "sub-mia"}, Secrets: secrets,
		Checker: okChecker{}, Sender: okSender{},
	}}
	return deps, secrets
}

const actionsBody = `{"ask":{"channels":{
  "email":{"from":"asks@shop.example","contacts":{"dataset":"olist_contacts","key":"order_id","address":"email"},"subject":"How was order {{.Subject}}?"},
  "sms":{"topicArn":"arn:aws:sns:eu-west-1:123456789012:asks"},
  "webhook":{"url":"https://hooks.example/catalog","secret":"s3cret"}},
  "approvers":["mia"]}}`

func TestPutProgramActionsStoresAndHidesTheSecret(t *testing.T) {
	deps, secrets := actionDeps()
	code, body := serve(t, deps, http.MethodPut, "/programs/review-request/actions", actionsBody)
	if code != http.StatusOK {
		t.Fatalf("status %d, body %v", code, body)
	}
	channels := body["ask"].(map[string]any)["channels"].(map[string]any)
	want := map[string]any{"enabled": true, "reason": "", "secretSet": true, "url": "https://hooks.example/catalog"}
	if diff := cmp.Diff(want, channels["webhook"]); diff != "" {
		t.Fatalf("webhook (-want +got):\n%s", diff)
	}
	sms := channels["sms"].(map[string]any)
	email := channels["email"].(map[string]any)
	if sms["enabled"] != false || sms["reason"] != "no such topic" || email["enabled"] != true {
		t.Fatalf("sms %v, email %v", sms, email)
	}
	if string(secrets["ceap/dev/program/review-request/webhook"]) != "s3cret" {
		t.Fatalf("secrets %v", secrets)
	}
}

func TestPutProgramActionsErrors(t *testing.T) {
	cases := []struct {
		name, path, body, code string
		status                 int
	}{
		{"unknown approver", "/programs/review-request/actions", `{"ask":{"channels":{},"approvers":["bob"]}}`, "unknown_approver", http.StatusBadRequest},
		{"bad column", "/programs/review-request/actions", `{"ask":{"channels":{"email":{"contacts":{"dataset":"d","key":"a b","address":"e"}}}}}`, "invalid_request", http.StatusBadRequest},
		{"unknown program", "/programs/other/actions", `{"ask":{"channels":{}}}`, "program_not_found", http.StatusNotFound},
		{"no body", "/programs/review-request/actions", ``, "invalid_request", http.StatusBadRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			deps, _ := actionDeps()
			if c.name == "unknown program" {
				deps.Programs = &memPrograms{}
			}
			code, body := serve(t, deps, http.MethodPut, c.path, c.body)
			if code != c.status || body["code"] != c.code {
				t.Fatalf("status %d, body %v", code, body)
			}
		})
	}
}

type kindExecutors map[string]store.ExecutorConfig

func (k kindExecutors) PutExecutorConfig(context.Context, store.ExecutorConfig) error { return nil }

func (k kindExecutors) GetExecutorConfig(_ context.Context, _, kind string) (store.ExecutorConfig, error) {
	c, ok := k[kind]
	if !ok {
		return store.ExecutorConfig{}, store.ErrExecutorNotConnected
	}
	return c, nil
}

func TestGetProgramActionsReturnsSavedStateWithoutSecrets(t *testing.T) {
	deps, _ := actionDeps()
	deps.Ask.Configs = kindExecutors{
		"ask":   {Channels: map[string]store.Channel{"webhook": {Enabled: true, URL: "https://hooks.example/a", SecretSet: true}}, Approvers: []string{"mia"}},
		"hold":  {Channels: map[string]store.Channel{"webhook": {Enabled: false, Reason: "timeout", URL: "https://hooks.example/h"}}},
		"route": {Route: &store.RouteConfig{Mode: "webhook", URL: "https://hooks.example/r", SecretArn: "arn:secret", Enabled: true}},
	}
	code, body := serve(t, deps, http.MethodGet, "/programs/review-request/actions", "")
	if code != http.StatusOK {
		t.Fatalf("status %d, body %v", code, body)
	}
	webhook := body["ask"].(map[string]any)["channels"].(map[string]any)["webhook"].(map[string]any)
	route := body["route"].(map[string]any)
	hold := body["hold"].(map[string]any)
	if webhook["secretSet"] != true || route["secretSet"] != true || hold["reason"] != "timeout" || body["fix"] != nil {
		t.Fatalf("body %v", body)
	}
	if raw, _ := json.Marshal(body); strings.Contains(string(raw), "arn:secret") {
		t.Fatalf("secret leaked: %s", raw)
	}
}

func TestGetProgramActionsErrors(t *testing.T) {
	deps, _ := actionDeps()
	deps.Programs = &memPrograms{}
	if code, body := serve(t, deps, http.MethodGet, "/programs/review-request/actions", ""); code != http.StatusNotFound {
		t.Fatalf("missing program: status %d, body %v", code, body)
	}
	deps, _ = actionDeps()
	deps.Ask.Configs = failingExecutors{}
	if code, _ := serve(t, deps, http.MethodGet, "/programs/review-request/actions", ""); code != http.StatusInternalServerError {
		t.Fatalf("store error: status %d", code)
	}
}

type failingExecutors struct{ kindExecutors }

func (failingExecutors) GetExecutorConfig(context.Context, string, string) (store.ExecutorConfig, error) {
	return store.ExecutorConfig{}, errors.New("boom")
}
