package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/executor/fix"
	"github.com/quannh0308/ceap/services/internal/executor/route"
	"github.com/quannh0308/ceap/services/internal/program"
	"github.com/quannh0308/ceap/services/internal/store"
)

type knownJobs map[string]bool

func (k knownJobs) CheckJob(_ context.Context, job string) error {
	if !k[job] {
		return errors.New("EntityNotFoundException: job not found")
	}
	return nil
}

type fakeTools struct{ err error }

func (f fakeTools) ListTools(context.Context, route.Server) ([]string, error) {
	return make([]string, 14), f.err
}

func (f fakeTools) CallTool(context.Context, route.Server, string, map[string]any) (route.ToolResult, error) {
	return route.ToolResult{}, f.err
}

func fixRouteDeps(toolErr error) (Deps, memSecrets, *memExecutors) {
	deps, secrets := actionDeps()
	configs := &memExecutors{stored: map[string]store.ExecutorConfig{}}
	deps.Programs = &memPrograms{versions: []program.Version{{ID: "data-fix", Version: 1}}}
	deps.Fix = fix.ConnectDeps{Configs: configs, Jobs: knownJobs{"ceap-dev-taxi-load": true}}
	deps.Route = route.ConnectDeps{Configs: configs, Secrets: secrets, Senders: route.Senders{
		Tools: fakeTools{err: toolErr}, Webhook: okSender{}, Sleep: func(context.Context, time.Duration) error { return nil },
	}}
	deps.Now = func() time.Time { return time.Unix(0, 0) }
	return deps, secrets, configs
}

const fixRouteBody = `{"fix":{"job":"ceap-dev-taxi-load"},"route":{"mode":"mcp",
  "server":{"name":"github","url":"https://mcp.example.com/mcp","secret":"tok"},"allowedTools":["create_issue"]}}`

func TestPutProgramActionsConnectsFixAndRoute(t *testing.T) {
	deps, secrets, _ := fixRouteDeps(nil)
	code, body := serve(t, deps, http.MethodPut, "/programs/data-fix/actions", fixRouteBody)
	if code != http.StatusOK {
		t.Fatalf("status %d, body %v", code, body)
	}
	fixOut, routeOut := body["fix"].(map[string]any), body["route"].(map[string]any)
	if fixOut["enabled"] != true || fixOut["job"] != "ceap-dev-taxi-load" {
		t.Fatalf("fix = %v", fixOut)
	}
	test := routeOut["test"].(map[string]any)
	if routeOut["enabled"] != true || routeOut["secretSet"] != true || test["tools"] != float64(14) || test["ok"] != true {
		t.Fatalf("route = %v", routeOut)
	}
	if strings.Contains(fmt.Sprint(body), "tok") || string(secrets["ceap/dev/program/data-fix/route"]) != "tok" {
		t.Fatalf("secret leaked or not stored: %v %v", body, secrets)
	}
}

func TestPutProgramActionsDisablesAFailedConnection(t *testing.T) {
	deps, _, configs := fixRouteDeps(errors.New("dial tcp: connection refused"))
	body := strings.Replace(fixRouteBody, "ceap-dev-taxi-load", "ceap-dev-missing", 1)
	code, out := serve(t, deps, http.MethodPut, "/programs/data-fix/actions", body)
	if code != http.StatusOK {
		t.Fatalf("status %d, body %v", code, out)
	}
	fixOut, routeOut := out["fix"].(map[string]any), out["route"].(map[string]any)
	if fixOut["enabled"] != false || !strings.Contains(fixOut["reason"].(string), "not found") {
		t.Fatalf("fix = %v", fixOut)
	}
	if routeOut["enabled"] != false || !strings.Contains(routeOut["reason"].(string), "connection refused") {
		t.Fatalf("route = %v", routeOut)
	}
	if c := configs.stored["data-fix"]; c.Route == nil || c.Route.Enabled {
		t.Fatalf("stored = %+v", c)
	}
}

func TestPutProgramActionsFixAndRouteErrors(t *testing.T) {
	cases := []struct {
		name, path, body, code string
		status                 int
	}{
		{"empty body", "/programs/data-fix/actions", `{}`, "invalid_request", http.StatusBadRequest},
		{"job outside stage", "/programs/data-fix/actions", `{"fix":{"job":"other-load"}}`, "job_not_allowed", http.StatusUnprocessableEntity},
		{"bad mode", "/programs/data-fix/actions", `{"route":{"mode":"fax"}}`, "invalid_request", http.StatusBadRequest},
		{"unknown program", "/programs/nope/actions", `{"route":{"mode":"webhook","url":"https://h.example"}}`, "program_not_found", http.StatusNotFound},
		{"unknown program fix", "/programs/nope/actions", `{"fix":{"job":"ceap-dev-taxi-load"}}`, "program_not_found", http.StatusNotFound},
	}
	for _, tc := range cases {
		deps, _, _ := fixRouteDeps(nil)
		if strings.Contains(tc.path, "nope") {
			deps.Programs = &memPrograms{}
		}
		code, body := serve(t, deps, http.MethodPut, tc.path, tc.body)
		if code != tc.status || body["code"] != tc.code {
			t.Fatalf("%s: status %d, body %v", tc.name, code, body)
		}
	}
}

func TestPutProgramActionsTestsAWebhookRoute(t *testing.T) {
	deps, _, _ := fixRouteDeps(nil)
	code, body := serve(t, deps, http.MethodPut, "/programs/data-fix/actions", `{"route":{"mode":"webhook","url":"https://h.example","secret":"s"}}`)
	routeOut := body["route"].(map[string]any)
	if code != http.StatusOK || routeOut["enabled"] != true || routeOut["url"] != "https://h.example" {
		t.Fatalf("status %d, route %v", code, routeOut)
	}
}
