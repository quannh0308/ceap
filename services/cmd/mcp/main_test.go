package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"

	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/app"
	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/mcp"
)

const initialize = `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-06-18","capabilities":{},"clientInfo":{"name":"t","version":"1"}}}`

func newTestHandler() http.Handler {
	srv := mcp.NewServer(api.Guard(config.Config{Stage: "dev"}, api.Deps{}, nil, nil), mcp.Tools, "v1", slog.New(slog.DiscardHandler))
	return newHTTPHandler(srv)
}

func TestHTTPHandlerIsStatelessJSON(t *testing.T) {
	h := newTestHandler()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/mcp", strings.NewReader(initialize))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	h.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Type"), "application/json") || !strings.Contains(rec.Body.String(), `"name":"ceap"`) {
		t.Fatalf("%d %s %s", rec.Code, rec.Header(), rec.Body)
	}
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/mcp", http.NoBody))
	if rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("GET = %d", rec.Code)
	}
}

func TestForwardMessageSendsTheToken(t *testing.T) {
	var auth string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth = r.Header.Get("Authorization")
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "fail") {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}`))
	}))
	defer srv.Close()
	reply, err := forwardMessage(context.Background(), srv.Client(), srv.URL, client.Tokens{IDToken: "tok"}, []byte(initialize))
	if err != nil || auth != "Bearer tok" || !strings.Contains(string(reply), `"result"`) {
		t.Fatalf("reply=%s err=%v auth=%s", reply, err, auth)
	}
	if _, err := forwardMessage(context.Background(), srv.Client(), srv.URL, client.Tokens{}, []byte(`"fail"`)); !errors.Is(err, errForwardFailed) {
		t.Fatalf("err = %v", err)
	}
	if _, err := forwardMessage(context.Background(), srv.Client(), "http://127.0.0.1:1/mcp", client.Tokens{}, []byte(`{}`)); err == nil {
		t.Fatal("expected a connection error")
	}
	if _, err := forwardMessage(context.Background(), srv.Client(), "::bad", client.Tokens{}, []byte(`{}`)); err == nil {
		t.Fatal("expected a request error")
	}
}

func newForwarder(url string, expires time.Time, refresh func(context.Context, client.Tokens) (client.Tokens, error)) *forwarder {
	now := time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)
	return &forwarder{http: http.DefaultClient, url: url, tokens: client.Tokens{IDToken: "old", ExpiresAt: now.Add(expires.Sub(now))},
		refresh: refresh, now: func() time.Time { return now }, log: slog.New(slog.DiscardHandler)}
}

func TestPumpRefreshesTheTokenAndForwardsEachLine(t *testing.T) {
	var seen []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seen = append(seen, r.Header.Get("Authorization"))
		body, _ := io.ReadAll(r.Body)
		if strings.Contains(string(body), "notifications/") {
			w.WriteHeader(http.StatusAccepted)
			return
		}
		_, _ = w.Write([]byte(`{"jsonrpc":"2.0","id":1,"result":{}}` + "\n"))
	}))
	defer srv.Close()
	soon := time.Date(2026, 12, 10, 9, 2, 0, 0, time.UTC)
	f := newForwarder(srv.URL, soon, func(context.Context, client.Tokens) (client.Tokens, error) {
		return client.Tokens{IDToken: "new", ExpiresAt: soon.Add(time.Hour)}, nil
	})
	var out bytes.Buffer
	in := initialize + "\n\n" + `{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n"
	if err := f.pump(context.Background(), strings.NewReader(in), &out); err != nil {
		t.Fatal(err)
	}
	if strings.Count(out.String(), "\n") != 1 || len(seen) != 2 || seen[0] != "Bearer new" {
		t.Fatalf("out=%q seen=%v", out.String(), seen)
	}
}

func TestPumpReportsAFailedRefreshAsAnInternalError(t *testing.T) {
	f := newForwarder("http://127.0.0.1:1/mcp", time.Time{}, func(context.Context, client.Tokens) (client.Tokens, error) {
		return client.Tokens{}, errors.New("expired")
	})
	var out bytes.Buffer
	if err := f.pump(context.Background(), strings.NewReader(initialize+"\n"+`{"method":"x"}`+"\nnot json\n"), &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"code":-32603`) || !strings.Contains(out.String(), "ceap login") || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("out = %q", out.String())
	}
	f = newForwarder("http://127.0.0.1:1/mcp", time.Now().Add(24*time.Hour), nil)
	f.now = time.Now
	out.Reset()
	if err := f.pump(context.Background(), strings.NewReader(initialize+"\n"), &out); err != nil || !strings.Contains(out.String(), `"code":-32603`) {
		t.Fatalf("out = %q err = %v", out.String(), err)
	}
}

func TestRunMainWithoutATokenFileAsksToLogIn(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	var stdout, stderr bytes.Buffer
	code := runMain(context.Background(), []string{"--stdio", "--stage", "dev"}, strings.NewReader(""), &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "run ceap login --stage dev") || stdout.Len() != 0 {
		t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr.String(), stdout.String())
	}
	if code := runMain(context.Background(), []string{"--stdio"}, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Fatalf("no stage: %d", code)
	}
	if code := runMain(context.Background(), []string{"--nope"}, strings.NewReader(""), &stdout, &stderr); code != 2 {
		t.Fatalf("bad flag: %d", code)
	}
}

func TestRunMainInLambdaModeFailsWithoutConfig(t *testing.T) {
	t.Setenv("CEAP_STAGE", "")
	var stdout, stderr bytes.Buffer
	if code := runMain(context.Background(), nil, strings.NewReader(""), &stdout, &stderr); code != 1 || !strings.Contains(stderr.String(), "start mcp") {
		t.Fatalf("code=%d stderr=%q", code, stderr.String())
	}
}

func TestBuildRunDepsHasRunDepsButNoSendChannels(t *testing.T) {
	deps := buildRunDeps(awsConfigForTest(), config.Config{TableName: "t"}, app.Catalog{})
	if deps.Ask.Sender != nil || deps.Ask.Secrets != nil || deps.Results.Results != nil || deps.Presigner != nil || deps.ActionDetails == nil {
		t.Fatalf("send channels in deps = %+v", deps)
	}
	if deps.Ask.Configs == nil || deps.Tokens == nil || deps.Approvers == nil || deps.Runs == nil || deps.Catalog == nil || deps.Starter == nil || deps.Events == nil {
		t.Fatalf("run deps missing: %+v", deps)
	}
}

func TestBuildToolsAddsTheWriteTools(t *testing.T) {
	deps := buildRunDeps(awsConfigForTest(), config.Config{TableName: "t"}, app.Catalog{})
	tools := buildTools(deps, deps.Approvers)
	names := map[string]bool{}
	for _, tool := range tools {
		names[tool.Name] = true
	}
	if len(tools) != len(mcp.Tools)+2 || !names[api.ToolStartRun] || !names[api.ToolApproveRun] {
		t.Fatalf("tools = %v", names)
	}
}

func awsConfigForTest() aws.Config {
	return aws.Config{Region: "eu-west-1"}
}
