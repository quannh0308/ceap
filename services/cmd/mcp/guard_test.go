package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/awslabs/aws-lambda-go-api-proxy/httpadapter"

	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/config"
	"github.com/quannh0308/ceap/services/internal/platform/org"
	"github.com/quannh0308/ceap/services/internal/platform/org/orgtest"
)

func exampleOrg(mode org.Mode) (*orgtest.Mem, api.Deps) {
	m := orgtest.Example()
	m.Enforce = mode
	m.Owners["dataset|paysim"] = org.Owner{Kind: "dataset", ID: "paysim", Unit: "u_fraud"}
	m.Give("tuan", "u_orders", org.Scientist)
	return m, api.Deps{Org: &org.Manager{Store: m, Resolver: org.NewResolver(m, nil)}}
}

func callTool(t *testing.T, claims map[string]string, tool, args string, m *orgtest.Mem, deps api.Deps) (status int, text string) {
	t.Helper()
	srv := buildServer(config.Config{Stage: "dev"}, deps, m, slog.New(slog.DiscardHandler))
	body := `{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"` + tool + `","arguments":` + args + `}}`
	ev := events.APIGatewayV2HTTPRequest{RawPath: "/mcp", Body: body, Headers: map[string]string{
		"content-type": "application/json", "accept": "application/json, text/event-stream",
	}, RequestContext: events.APIGatewayV2HTTPRequestContext{
		HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: http.MethodPost, Path: "/mcp"},
		Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{
			JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: claims},
		},
	}}
	resp, err := httpadapter.NewV2(newHTTPHandler(srv)).ProxyWithContext(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Result struct {
			Content []struct{ Text string } `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(resp.Body), &out); err != nil || len(out.Result.Content) == 0 {
		t.Fatalf("%d %s %v", resp.StatusCode, resp.Body, err)
	}
	var toolErr struct{ Status int }
	_ = json.Unmarshal([]byte(out.Result.Content[0].Text), &toolErr)
	return toolErr.Status, out.Result.Content[0].Text
}

func TestTheLambdaMCPServerRefusesAFraudToolCallToAnOrdersScientist(t *testing.T) {
	m, deps := exampleOrg(org.ModeOn)
	claims := map[string]string{"sub": "tuan", "username": "tuan", "token_use": "access"}
	status, text := callTool(t, claims, "data_brain", `{"id":"paysim"}`, m, deps)
	if status != http.StatusNotFound || !strings.Contains(text, `"code":"not_found"`) {
		t.Fatalf("%d %s", status, text)
	}
}

func TestATokenWithoutSubGets401(t *testing.T) {
	m, deps := exampleOrg(org.ModeOn)
	status, text := callTool(t, map[string]string{"username": "tuan", "token_use": "access"}, "data_brain", `{"id":"paysim"}`, m, deps)
	if status != http.StatusUnauthorized {
		t.Fatalf("%d %s", status, text)
	}
}

func TestTheAgentIsAViewerOfTheRootUnit(t *testing.T) {
	m, deps := exampleOrg(org.ModeOn)
	tools := buildAgentTools(agentGuard(config.Config{Stage: "dev"}, deps, m))
	for _, tool := range tools {
		if tool.Name != "explain_dataset" {
			continue
		}
		out, err := tool.Call(context.Background(), json.RawMessage(`{"id":"no_owner"}`))
		if err != nil || !strings.Contains(out, `"status":404`) {
			t.Fatalf("%s %v", out, err)
		}
		return
	}
	t.Fatal("no explain_dataset tool")
}
