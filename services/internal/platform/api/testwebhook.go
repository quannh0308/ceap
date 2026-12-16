package api

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"

	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
	"github.com/quannh0308/ceap/services/internal/act/executor/route"
)

const (
	TestWebhookPath   = "/test/webhook"
	SmokeWebhooksPath = "smoke/webhooks/"
	ProdStage         = "prod"
	maxWebhookBytes   = 64 << 10
	smokeProgram      = "data-fix"
)

type SecretGetter interface {
	GetSecret(ctx context.Context, name string) ([]byte, error)
}

type ObjectWriter interface {
	PutSmokeObject(ctx context.Context, key string, body []byte) error
}

type TestWebhookDeps struct {
	Secrets    SecretGetter
	Objects    ObjectWriter
	NewID      func() string
	FailStatus int
}

func WithTestWebhook(stage string, deps TestWebhookDeps, next http.Handler) http.Handler {
	if stage == ProdStage {
		return next
	}
	mux := http.NewServeMux()
	mux.Handle("/", next)
	mux.HandleFunc("POST "+TestWebhookPath, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(receiveTestWebhook(r, stage, deps))
	})
	return mux
}

func receiveTestWebhook(r *http.Request, stage string, deps TestWebhookDeps) int {
	if deps.FailStatus >= http.StatusInternalServerError {
		return deps.FailStatus
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, maxWebhookBytes))
	if err != nil {
		return http.StatusBadRequest
	}
	secret, err := deps.Secrets.GetSecret(r.Context(), route.SecretName(stage, smokeProgram))
	if err != nil {
		slog.ErrorContext(r.Context(), "read test webhook secret", "error", err)
		return http.StatusInternalServerError
	}
	if !hold.VerifySignature(secret, r.Header.Get(hold.HeaderTimestamp), body, r.Header.Get(hold.HeaderSignature)) {
		return http.StatusUnauthorized
	}
	key := fmt.Sprintf("%s%s.json", SmokeWebhooksPath, deps.NewID())
	if err := deps.Objects.PutSmokeObject(r.Context(), key, body); err != nil {
		slog.ErrorContext(r.Context(), "store test webhook", "error", err)
		return http.StatusInternalServerError
	}
	return http.StatusNoContent
}
