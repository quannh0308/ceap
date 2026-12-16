package api

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
)

type memObjects struct {
	keys []string
	err  error
}

func (m *memObjects) PutSmokeObject(_ context.Context, key string, _ []byte) error {
	m.keys = append(m.keys, key)
	return m.err
}

type oneSecret map[string][]byte

func (o oneSecret) GetSecret(_ context.Context, name string) ([]byte, error) {
	v, ok := o[name]
	if !ok {
		return nil, errors.New("no such secret")
	}
	return v, nil
}

func signedRequest(t *testing.T, secret []byte, body string) *http.Request {
	t.Helper()
	var seen *http.Request
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { seen = r.Clone(context.Background()) }))
	defer ts.Close()
	w := &hold.HTTPWebhook{Client: ts.Client(), Now: func() time.Time { return time.Unix(100, 0) }}
	if _, err := w.PostWebhook(context.Background(), ts.URL, secret, []byte(body)); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, TestWebhookPath, bytes.NewBufferString(body))
	req.Header = seen.Header
	return req
}

func webhookDeps(objects *memObjects) TestWebhookDeps {
	return TestWebhookDeps{
		Secrets: oneSecret{"ceap/dev/program/data-fix/route": []byte("s3cret")}, Objects: objects,
		NewID: func() string { return "01J" },
	}
}

func TestTestWebhookStoresASignedBody(t *testing.T) {
	objects := &memObjects{}
	h := WithTestWebhook("dev", webhookDeps(objects), http.NotFoundHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, signedRequest(t, []byte("s3cret"), `{"subject":"2026-01-10"}`))
	if rec.Code != http.StatusNoContent || len(objects.keys) != 1 || objects.keys[0] != "smoke/webhooks/01J.json" {
		t.Fatalf("status %d, keys %v", rec.Code, objects.keys)
	}
}

func TestTestWebhookRejectsAWrongSignature(t *testing.T) {
	objects := &memObjects{}
	h := WithTestWebhook("dev", webhookDeps(objects), http.NotFoundHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, signedRequest(t, []byte("wrong"), `{}`))
	if rec.Code != http.StatusUnauthorized || len(objects.keys) != 0 {
		t.Fatalf("status %d, keys %v", rec.Code, objects.keys)
	}
}

func TestTestWebhookFailures(t *testing.T) {
	objects := &memObjects{err: errors.New("boom")}
	rec := httptest.NewRecorder()
	WithTestWebhook("dev", webhookDeps(objects), http.NotFoundHandler()).ServeHTTP(rec, signedRequest(t, []byte("s3cret"), `{}`))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
	deps := webhookDeps(&memObjects{})
	deps.Secrets = oneSecret{}
	rec = httptest.NewRecorder()
	WithTestWebhook("dev", deps, http.NotFoundHandler()).ServeHTTP(rec, signedRequest(t, []byte("s3cret"), `{}`))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status %d", rec.Code)
	}
}

func TestTestWebhookIsAbsentInProd(t *testing.T) {
	h := WithTestWebhook("prod", webhookDeps(&memObjects{}), http.NotFoundHandler())
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, TestWebhookPath, strings.NewReader("{}")))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("status %d", rec.Code)
	}
	rec = httptest.NewRecorder()
	WithTestWebhook("dev", webhookDeps(&memObjects{}), http.NotFoundHandler()).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", http.NoBody))
	if rec.Code != http.StatusNotFound {
		t.Fatalf("other paths must reach the API, status %d", rec.Code)
	}
}

func TestTestWebhookAnswersTheGameDayStatus(t *testing.T) {
	objects := &memObjects{}
	deps := webhookDeps(objects)
	deps.FailStatus = http.StatusInternalServerError
	rec := httptest.NewRecorder()
	WithTestWebhook("dev", deps, http.NotFoundHandler()).ServeHTTP(rec, signedRequest(t, []byte("s3cret"), `{}`))
	if rec.Code != http.StatusInternalServerError || len(objects.keys) != 0 {
		t.Fatalf("status %d, keys %v", rec.Code, objects.keys)
	}
}
