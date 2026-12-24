package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/aws/aws-lambda-go/events"
	"github.com/awslabs/aws-lambda-go-api-proxy/core"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

var wantTools = map[string]string{
	"ask_ceap":          "AskCeap",
	"ask_ceap_result":   "GetFreeAsk",
	"get_memo":          "GetMemo",
	"get_model_gaps":    "GetModelGaps",
	"get_model_health":  "GetModelHealth",
	"get_model_view":    "GetModelView",
	"list_audit":        "ListAudit",
	"list_models":       "ListModels",
	"explain_dataset":   "GetDataset",
	"list_gaps":         "GetRun",
	"draft_program":     "PostProgramDraft",
	"preview_actions":   "PostProgramPreview",
	"explain_action":    "GetRunAction",
	"get_readout":       "GetProgramReadout",
	"list_apps":         "ListApps",
	"explain_app":       "GetApp",
	"list_findings":     "GetDatasetInsights",
	"list_candidates":   "ListProgramCandidates",
	"explain_candidate": "ExplainCandidate",
	"list_data_needs":   "ListDataNeeds",
	"list_questions":    "ListDatasetQuestions",
	"data_home":         "GetDataHome",
	"list_products":     "ListDatasetProducts",
	"dataset_customers": "GetDatasetCustomers",
	"list_actions":      "ListDatasetActions",
	"status_columns":    "GetDatasetStatusColumns",
	"data_brain":        "GetDataBrain",
	"read_brief":        "GetDataBrief",
	"list_claims":       "ListDataClaims",
	"list_proposals":    "ListDataProposals",
	"list_packs":        "ListPacks",
	"get_pipeline":      "GetPipeline",
	"list_units":        "ListUnits",
	"get_unit":          "GetUnit",
	"list_recipes":      "ListRecipes",
	"get_recipe":        "GetRecipe",
}

func findTool(t failer, name string) *Tool {
	t.Helper()
	for i := range Tools {
		if Tools[i].Name == name {
			return &Tools[i]
		}
	}
	t.Fatalf("no tool %s", name)
	return nil
}

func TestEachToolMapsToOneAPIHandler(t *testing.T) {
	iface := reflect.TypeFor[gen.StrictServerInterface]()
	seen := map[string]bool{}
	for i := range Tools {
		tool := &Tools[i]
		if seen[tool.Name] {
			t.Errorf("tool %s is defined twice", tool.Name)
		}
		seen[tool.Name] = true
		if wantTools[tool.Name] != tool.Operation {
			t.Errorf("tool %s maps to %s, want %s", tool.Name, tool.Operation, wantTools[tool.Name])
		}
		if _, ok := iface.MethodByName(tool.Operation); !ok {
			t.Errorf("tool %s has no handler %s", tool.Name, tool.Operation)
		}
		if !json.Valid(tool.InputSchema) || tool.Description == "" {
			t.Errorf("tool %s has no description or a bad schema", tool.Name)
		}
	}
	if len(Tools) != len(wantTools) {
		t.Fatalf("got %d tools, want %d", len(Tools), len(wantTools))
	}
}

func callFake(t failer, h *fakeHandler, name, args string) (*sdk.CallToolResult, string, error) {
	t.Helper()
	var logs bytes.Buffer
	res, err := callTool(context.Background(), findTool(t, name), h, json.RawMessage(args), slog.New(slog.NewJSONHandler(&logs, nil)))
	return res, logs.String(), err
}

func readText(t failer, res *sdk.CallToolResult) string {
	t.Helper()
	text, ok := res.Content[0].(*sdk.TextContent)
	if !ok {
		t.Fatalf("content = %#v", res.Content)
	}
	return text.Text
}

func TestCallToolMapsHandlerErrors(t *testing.T) {
	cases := []struct {
		name, tool, args, code string
		status                 int
	}{
		{"domain error", "explain_action", `{"runId":"r","actionId":"a"}`, "action_not_found", http.StatusNotFound},
		{"typed error", "get_readout", `{"id":"p"}`, "readout_running", http.StatusServiceUnavailable},
		{"unknown error", "explain_dataset", `{"id":"boom"}`, "internal", http.StatusInternalServerError},
	}
	for _, c := range cases {
		res, _, err := callFake(t, &fakeHandler{}, c.tool, c.args)
		if err != nil || !res.IsError {
			t.Fatalf("%s: res=%+v err=%v", c.name, res, err)
		}
		var body ToolError
		if err := json.Unmarshal([]byte(readText(t, res)), &body); err != nil || body.Status != c.status || body.Code != c.code {
			t.Errorf("%s: body = %+v (%v)", c.name, body, err)
		}
	}
	shaped := shapeError(Result{Status: http.StatusBadGateway, Body: []byte("not json")})
	if !strings.Contains(string(shaped.Body), `"code":"Bad Gateway"`) {
		t.Fatalf("shaped = %s", shaped.Body)
	}
}

func TestCallToolRejectsBadArguments(t *testing.T) {
	for _, args := range []string{`[]`, `{}`, `{"runId":"r","actionId":""}`, `{"runId":"r","actionId":"a","extra":1}`} {
		_, logs, err := callFake(t, &fakeHandler{}, "explain_action", args)
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) || rpc.Code != jsonrpc.CodeInvalidParams {
			t.Errorf("%s: err = %v", args, err)
		}
		if !strings.Contains(logs, `"status":400`) {
			t.Errorf("%s: logs = %s", args, logs)
		}
	}
	if _, _, err := callFake(t, &fakeHandler{}, "draft_program", ``); err != nil {
		t.Fatalf("empty arguments: %v", err)
	}
}

func TestCallToolReportsATimeout(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	res, err := callTool(ctx, findTool(t, "explain_dataset"), &fakeHandler{}, json.RawMessage(`{"id":"d"}`), slog.New(slog.DiscardHandler))
	if err != nil || !res.IsError || !strings.Contains(readText(t, res), `"status":504`) {
		t.Fatalf("res=%+v err=%v", res, err)
	}
}

func TestToolResultCarriesTheHandlerBody(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		d := gen.Dataset{Id: rapid.StringMatching(`[a-z_]{1,20}`).Draw(rt, "id"), Version: rapid.IntRange(1, 999).Draw(rt, "v"),
			RowCount: rapid.Int64Range(0, 1<<40).Draw(rt, "rows"), Status: "ready"}
		res, _, err := callFake(rt, &fakeHandler{dataset: d}, "explain_dataset", `{"id":"`+d.Id+`"}`)
		if err != nil || res.IsError {
			rt.Fatalf("res=%+v err=%v", res, err)
		}
		want, _ := json.Marshal(d)
		if strings.TrimSpace(readText(rt, res)) != string(want) {
			rt.Fatalf("got %s want %s", readText(rt, res), want)
		}
	})
}

func TestCapResultKeepsEveryResultWithinTheLimit(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		limit := rapid.IntRange(64, 4096).Draw(rt, "limit")
		body := []byte(rapid.StringN(0, 3*limit, -1).Draw(rt, "body"))
		out, truncated := capResult(body, limit)
		if len(out) > limit {
			rt.Fatalf("len %d > %d", len(out), limit)
		}
		if truncated != (len(body) > limit) {
			rt.Fatalf("truncated=%v for %d bytes", truncated, len(body))
		}
	})
	if out, ok := capResult([]byte(strings.Repeat("\x01", 100)), 20); !ok || string(out) != `{"truncated":true}` {
		t.Fatalf("out = %s", out)
	}
}

func TestLogLineHashesArgumentsAndHidesTheirValues(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		value := "secret" + rapid.StringMatching(`[A-Za-z0-9]{4,16}`).Draw(rt, "value")
		args := `{"id":"` + value + `"}`
		_, logs, _ := callFake(rt, &fakeHandler{}, "explain_dataset", args)
		if strings.Contains(logs, value) || !strings.Contains(logs, hashArgs(json.RawMessage(args))) {
			rt.Fatalf("logs = %s", logs)
		}
		for _, key := range []string{`"msg":"mcp_tool_call"`, `"tool":"explain_dataset"`, `"durationMs"`, `"truncated":false`} {
			if !strings.Contains(logs, key) {
				rt.Fatalf("missing %s in %s", key, logs)
			}
		}
	})
}

func withClaims(t *testing.T, claims map[string]string) context.Context {
	t.Helper()
	ev := events.APIGatewayV2HTTPRequest{RawPath: "/mcp", RequestContext: events.APIGatewayV2HTTPRequestContext{
		HTTP: events.APIGatewayV2HTTPRequestContextHTTPDescription{Method: http.MethodPost},
		Authorizer: &events.APIGatewayV2HTTPRequestContextAuthorizerDescription{
			JWT: &events.APIGatewayV2HTTPRequestContextAuthorizerJWTDescription{Claims: claims},
		},
	}}
	req, err := (&core.RequestAccessorV2{}).EventToRequestWithContext(context.Background(), ev)
	if err != nil {
		t.Fatal(err)
	}
	return req.Context()
}

func TestReadUserIsTheSubOnly(t *testing.T) {
	if readUser(withClaims(t, map[string]string{"sub": "s1", "username": "mia"})) != "s1" {
		t.Fatal("expected s1")
	}
	if readUser(withClaims(t, map[string]string{"username": "mia", "client_id": "c1"})) != "" {
		t.Fatal("a token without sub names nobody")
	}
	if readUser(withClaims(t, map[string]string{})) != "" || readUser(context.Background()) != "" {
		t.Fatal("expected no user")
	}
}

func TestRecordResponseReportsAnEncodeFailure(t *testing.T) {
	if _, err := recordResponse(func(http.ResponseWriter) error { return errors.New("x") }); err == nil {
		t.Fatal("expected an error")
	}
}

type failer interface {
	Helper()
	Fatalf(format string, args ...any)
}

func TestEachToolCallsItsHandler(t *testing.T) {
	args := map[string]string{
		"explain_dataset": `{"id":"d","query":{"include":"profile"}}`,
		"list_gaps":       `{"id":"r","query":{"include":"gaps","limit":5}}`,
		"draft_program":   `{"body":{"datasetId":"d","template":"catalog-fill"}}`,
		"preview_actions": `{"id":"p","body":{}}`,
		"explain_action":  `{"runId":"r","actionId":"a"}`,
		"get_readout":     `{"id":"p","query":{"from":"2026-12-01"}}`,
		"list_apps":       `{}`,
		"explain_app":     `{"id":"catalog-fill"}`,
	}
	h := &fakeHandler{action: gen.ActionDetail{ActionId: "a"}}
	for name, a := range args {
		if _, _, err := callFake(t, h, name, a); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(h.calls) != len(args) {
		t.Fatalf("calls = %v", h.calls)
	}
}
