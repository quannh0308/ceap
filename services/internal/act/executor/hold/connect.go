package hold

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/program"
	"github.com/quannh0308/ceap/services/internal/platform/store"
)

var ErrBadHold = errors.New("invalid_executor_config")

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
	Webhook  Webhook
	Stage    string
	Now      func() time.Time
}

type ConnectInput struct {
	ProgramID, URL, Secret string
}

func ConnectHold(ctx context.Context, deps ConnectDeps, in ConnectInput) (store.ExecutorConfig, error) {
	if _, err := deps.Programs.GetLatestProgram(ctx, in.ProgramID); err != nil {
		return store.ExecutorConfig{}, err
	}
	if !strings.HasPrefix(in.URL, "https://") {
		return store.ExecutorConfig{}, fmt.Errorf("hold.url %q must be https: %w", in.URL, ErrBadHold)
	}
	ch := store.Channel{URL: in.URL, SecretSet: in.Secret != ""}
	if ch.SecretSet {
		if err := deps.Secrets.PutSecret(ctx, SecretName(deps.Stage, in.ProgramID), []byte(in.Secret)); err != nil {
			return store.ExecutorConfig{}, err
		}
	}
	err := testHold(ctx, deps.Webhook, in)
	ch.Enabled = err == nil
	if err != nil {
		ch.Reason = err.Error()
	}
	cfg := store.ExecutorConfig{
		ProgramID: in.ProgramID, Kind: Kind, Channels: map[string]store.Channel{"webhook": ch},
		UpdatedAt: deps.Now().UTC().Truncate(time.Second),
	}
	return cfg, deps.Configs.PutExecutorConfig(ctx, cfg)
}

func testHold(ctx context.Context, w Webhook, in ConnectInput) error {
	status, err := w.PostWebhook(ctx, in.URL, []byte(in.Secret), []byte(`{"test":true}`))
	if err != nil {
		return err
	}
	if status >= http.StatusMultipleChoices {
		return fmt.Errorf("webhook answered %d", status)
	}
	return nil
}
