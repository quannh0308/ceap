package route

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/act/executor/hold"
)

type fakeIssues struct {
	mu      sync.Mutex
	calls   []map[string]any
	auth    []string
	failFor int
}

func (f *fakeIssues) handle(_ context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	var args map[string]any
	if err := json.Unmarshal(req.Params.Arguments, &args); err != nil {
		return nil, err
	}
	f.calls = append(f.calls, args)
	if len(f.calls) <= f.failFor {
		return &sdk.CallToolResult{IsError: true, Content: []sdk.Content{&sdk.TextContent{Text: "rate limited"}}}, nil
	}
	return &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: "issue 7"}}}, nil
}

func startIssueServer(t *testing.T, f *fakeIssues) Server {
	t.Helper()
	srv := sdk.NewServer(&sdk.Implementation{Name: "fake-github", Version: "1"}, nil)
	schema := json.RawMessage(`{"type":"object"}`)
	srv.AddTool(&sdk.Tool{Name: "create_issue", InputSchema: schema}, f.handle)
	srv.AddTool(&sdk.Tool{Name: "list_issues", InputSchema: schema}, f.handle)
	handler := sdk.NewStreamableHTTPHandler(func(*http.Request) *sdk.Server { return srv }, &sdk.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.auth = append(f.auth, r.Header.Get("Authorization"))
		f.mu.Unlock()
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.Close)
	return Server{Name: "github", URL: ts.URL, Token: "tok"}
}

func noSleep(context.Context, time.Duration) error { return nil }

func sampleGap() Gap {
	return Gap{Program: "data-fix", RunID: "r1", ActionID: "a1", Subject: "2026-01-10", Reason: "missing", Rows: "0", ExpectedRows: "40"}
}

func mcpConfig(server Server) Config {
	return Config{
		Mode: ModeMCP, Server: server, Tool: "create_issue", AllowedTools: []string{"create_issue"},
		Arguments: map[string]string{"title": "ds_taxi_trips {{subject}} is {{reason}}", "body": "Rows {{rows}}, expected about {{expected_rows}}."},
	}
}

func TestDeliverGapCallsTheToolWithRenderedArguments(t *testing.T) {
	f := &fakeIssues{}
	server := startIssueServer(t, f)
	if err := DeliverGap(context.Background(), mcpConfig(server), sampleGap(), Senders{Tools: MCPClient{}, Sleep: noSleep}); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"title": "ds_taxi_trips 2026-01-10 is missing", "body": "Rows 0, expected about 40."}
	if len(f.calls) != 1 || f.calls[0]["title"] != want["title"] || f.calls[0]["body"] != want["body"] {
		t.Fatalf("calls = %v", f.calls)
	}
	if f.auth[0] != "Bearer tok" {
		t.Fatalf("auth = %v", f.auth)
	}
	names, err := MCPClient{}.ListTools(context.Background(), server)
	if err != nil || len(names) != 2 {
		t.Fatalf("tools %v, err %v", names, err)
	}
}

func TestDeliverGapRetriesAToolErrorThreeTimes(t *testing.T) {
	var waits []time.Duration
	sleep := func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	f := &fakeIssues{failFor: 3}
	if err := DeliverGap(context.Background(), mcpConfig(startIssueServer(t, f)), sampleGap(), Senders{Tools: MCPClient{}, Sleep: sleep}); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) != 4 || len(waits) != 3 || waits[2] != 16*time.Second {
		t.Fatalf("calls %d, waits %v", len(f.calls), waits)
	}
	f = &fakeIssues{failFor: 9}
	err := DeliverGap(context.Background(), mcpConfig(startIssueServer(t, f)), sampleGap(), Senders{Tools: MCPClient{}, Sleep: noSleep})
	if !errors.Is(err, ErrDeliveryFailed) || len(f.calls) != 4 {
		t.Fatalf("err %v, calls %d", err, len(f.calls))
	}
}

func TestDeliverGapRefusesAToolOutsideTheList(t *testing.T) {
	f := &fakeIssues{}
	cfg := mcpConfig(startIssueServer(t, f))
	cfg.Tool = "list_issues"
	if err := DeliverGap(context.Background(), cfg, sampleGap(), Senders{Tools: MCPClient{}, Sleep: noSleep}); !errors.Is(err, ErrToolNotAllowed) || len(f.calls) != 0 {
		t.Fatalf("err %v, calls %d", err, len(f.calls))
	}
}

func TestDeliverGapPostsASignedWebhook(t *testing.T) {
	var got struct {
		sig  string
		body Gap
	}
	ts := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		got.sig = r.Header.Get(hold.HeaderSignature)
		_ = json.NewDecoder(r.Body).Decode(&got.body)
	}))
	defer ts.Close()
	cfg := Config{Mode: ModeWebhook, URL: ts.URL, Secret: []byte("s")}
	webhook := &hold.HTTPWebhook{Client: ts.Client(), Now: func() time.Time { return time.Unix(1, 0) }}
	if err := DeliverGap(context.Background(), cfg, sampleGap(), Senders{Webhook: webhook, Sleep: noSleep}); err != nil {
		t.Fatal(err)
	}
	if got.body != sampleGap() || len(got.sig) < 10 {
		t.Fatalf("got %+v", got)
	}
}

func TestDeliverGapRetriesAFailingWebhook(t *testing.T) {
	calls := 0
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer ts.Close()
	webhook := &hold.HTTPWebhook{Client: ts.Client(), Now: time.Now}
	err := DeliverGap(context.Background(), Config{Mode: ModeWebhook, URL: ts.URL}, sampleGap(), Senders{Webhook: webhook, Sleep: noSleep})
	if !errors.Is(err, ErrDeliveryFailed) || calls != 4 {
		t.Fatalf("err %v, calls %d", err, calls)
	}
	stop := func(context.Context, time.Duration) error { return context.Canceled }
	if err := DeliverGap(context.Background(), Config{Mode: ModeWebhook, URL: ts.URL}, sampleGap(), Senders{Webhook: webhook, Sleep: stop}); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v", err)
	}
}

func TestMCPClientReportsAConnectFailure(t *testing.T) {
	ts := httptest.NewServer(http.NotFoundHandler())
	ts.Close()
	server := Server{Name: "gone", URL: ts.URL}
	if _, err := (MCPClient{HTTP: &http.Client{Timeout: time.Second}}).ListTools(context.Background(), server); err == nil {
		t.Fatal("want a connect error")
	}
	if _, err := (MCPClient{}).CallTool(context.Background(), server, "x", nil); err == nil {
		t.Fatal("want a connect error")
	}
}

func TestPropertyRenderedArgumentsAreGapStrings(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		field := rapid.StringMatching(`[ -~]{0,30}`)
		g := Gap{Subject: field.Draw(t, "subject"), Reason: field.Draw(t, "reason"), Rows: field.Draw(t, "rows"), ExpectedRows: field.Draw(t, "expected")}
		tmpl := map[string]string{"a": "{{subject}}", "b": "{{reason}}|{{rows}}|{{expected_rows}}"}
		out := RenderArguments(tmpl, g)
		if out["a"] != g.Subject || out["b"] != g.Reason+"|"+g.Rows+"|"+g.ExpectedRows {
			t.Fatalf("out = %v", out)
		}
	})
}
