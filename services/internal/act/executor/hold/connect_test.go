package hold

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

type connectPrograms struct {
	program.Store
	err error
}

func (p connectPrograms) GetLatestProgram(context.Context, string) (program.Version, error) {
	return program.Version{ID: "fraud-check", Version: 1}, p.err
}

type savedConfigs struct{ last store.ExecutorConfig }

func (s *savedConfigs) PutExecutorConfig(_ context.Context, c store.ExecutorConfig) error {
	s.last = c
	return nil
}

type putSecrets map[string][]byte

func (p putSecrets) PutSecret(_ context.Context, name string, v []byte) error {
	p[name] = v
	return nil
}

type answerWebhook struct {
	status int
	err    error
}

func (a answerWebhook) PostWebhook(context.Context, string, []byte, []byte) (int, error) {
	return a.status, a.err
}

func connectDeps(hook answerWebhook) (ConnectDeps, *savedConfigs, putSecrets) {
	configs, secrets := &savedConfigs{}, putSecrets{}
	return ConnectDeps{
		Programs: connectPrograms{}, Configs: configs, Secrets: secrets, Webhook: hook, Stage: "dev",
		Now: func() time.Time { return time.Unix(0, 0) },
	}, configs, secrets
}

func TestConnectHoldStoresTheWebhookChannel(t *testing.T) {
	tests := []struct {
		name    string
		hook    answerWebhook
		enabled bool
		reason  string
	}{
		{"answered 200", answerWebhook{status: 200}, true, ""},
		{"answered 500", answerWebhook{status: 500}, false, "webhook answered 500"},
		{"unreachable", answerWebhook{err: errors.New("connection refused")}, false, "connection refused"},
	}
	for _, tc := range tests {
		deps, configs, secrets := connectDeps(tc.hook)
		in := ConnectInput{ProgramID: "fraud-check", URL: "https://pay.example/release", Secret: "s"}
		cfg, err := ConnectHold(context.Background(), deps, in)
		ch := configs.last.Channels["webhook"]
		if err != nil || ch.Enabled != tc.enabled || ch.Reason != tc.reason || cfg.Kind != Kind {
			t.Fatalf("%s: cfg %+v err %v", tc.name, configs.last, err)
		}
		if !ch.SecretSet || string(secrets["ceap/dev/program/fraud-check/hold"]) != "s" {
			t.Fatalf("%s: secret not stored: %v", tc.name, secrets)
		}
	}
}

func TestConnectHoldRefusesBadInput(t *testing.T) {
	deps, configs, _ := connectDeps(answerWebhook{status: 200})
	if _, err := ConnectHold(context.Background(), deps, ConnectInput{ProgramID: "fraud-check", URL: "http://x"}); !errors.Is(err, ErrBadHold) {
		t.Fatalf("err = %v", err)
	}
	deps.Programs = connectPrograms{err: program.ErrProgramNotFound}
	if _, err := ConnectHold(context.Background(), deps, ConnectInput{ProgramID: "nope", URL: "https://x"}); !errors.Is(err, program.ErrProgramNotFound) {
		t.Fatalf("err = %v", err)
	}
	if configs.last.ProgramID != "" {
		t.Fatalf("stored %+v", configs.last)
	}
}

func TestConnectHoldWithoutASecret(t *testing.T) {
	deps, configs, secrets := connectDeps(answerWebhook{status: 204})
	if _, err := ConnectHold(context.Background(), deps, ConnectInput{ProgramID: "fraud-check", URL: "https://x"}); err != nil {
		t.Fatal(err)
	}
	if configs.last.Channels["webhook"].SecretSet || len(secrets) != 0 {
		t.Fatalf("stored %+v, secrets %v", configs.last, secrets)
	}
}
