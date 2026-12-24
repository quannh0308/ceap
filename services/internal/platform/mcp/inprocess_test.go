package mcp

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
	"pgregory.net/rapid"

	"github.com/quannh0308/ceap/services/internal/platform/access"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

var fixtureCalls = map[string]map[string]any{
	"explain_dataset":   {"id": "olist_orders", "query": map[string]any{"include": "profile"}},
	"list_gaps":         {"id": fixtureRunID, "query": map[string]any{"include": "gaps", "limit": 20}},
	"draft_program":     {"body": map[string]any{"datasetId": "olist_orders", "template": "review-request"}},
	"preview_actions":   {"id": "review-request", "body": map[string]any{"runDay": "2026-12-10"}},
	"explain_action":    {"runId": fixtureRunID, "actionId": "a1"},
	"get_readout":       {"id": "review-request", "query": map[string]any{"from": "2026-11-01", "to": "2026-12-09"}},
	"list_apps":         {},
	"explain_app":       {"id": "review-request"},
	"list_findings":     {"id": "olist_orders"},
	"list_data_needs":   {"id": "olist_orders"},
	"list_questions":    {"id": "olist_orders"},
	"list_candidates":   {"id": "review-request"},
	"explain_candidate": {"id": "review-request", "query": map[string]any{"candidate": "response-propensity@1"}},
}

func connectClient(t failer, h gen.StrictServerInterface) *sdk.ClientSession {
	ctx := context.Background()
	serverSide, clientSide := sdk.NewInMemoryTransports()
	if _, err := NewServer(access.Wrap(h, access.Config{}), Tools, "test", slog.New(slog.DiscardHandler)).Connect(ctx, serverSide, nil); err != nil {
		t.Fatalf("%v", err)
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(ctx, clientSide, nil)
	if err != nil {
		t.Fatalf("%v", err)
	}
	return cs
}

func callEachTool(t failer, cs *sdk.ClientSession) map[string]string {
	out := map[string]string{}
	for name, args := range fixtureCalls {
		res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		text, _ := res.Content[0].(*sdk.TextContent)
		if res.IsError {
			t.Fatalf("%s failed: %s", name, text.Text)
		}
		out[name] = text.Text
	}
	return out
}

func TestClientListsTheReadToolsAndCallsEach(t *testing.T) {
	cs := connectClient(t, newFixtureServer(newFixture(t, "Ord9x01", "mia@example.org")))
	defer cs.Close()
	if info := cs.InitializeResult(); info.ServerInfo.Name != "ceap" || info.ServerInfo.Version != "test" || info.Capabilities.Tools == nil {
		t.Fatalf("initialize = %+v", info)
	}
	listed, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatalf("%v", err)
	}
	var names []string
	for _, tool := range listed.Tools {
		names = append(names, tool.Name)
	}
	slices.Sort(names)
	if want := []string{"ask_ceap", "ask_ceap_result", "data_brain", "data_home", "dataset_customers", "draft_program", "explain_action", "explain_app", "explain_candidate", "explain_dataset", "get_memo", "get_model_gaps", "get_model_health", "get_model_view", "get_pipeline", "get_readout", "get_recipe", "get_unit", "list_actions", "list_apps", "list_audit", "list_candidates", "list_claims", "list_data_needs", "list_findings", "list_gaps", "list_models", "list_packs", "list_products", "list_proposals", "list_questions", "list_recipes", "list_units", "preview_actions", "read_brief", "status_columns"}; !slices.Equal(names, want) {
		t.Fatalf("tools = %v", names)
	}
	results := callEachTool(t, cs)
	if !strings.Contains(results["preview_actions"], `"runId"`) || !strings.Contains(results["get_readout"], `"programId":"review-request"`) {
		t.Fatalf("results = %v", results)
	}
	if !strings.Contains(results["list_findings"], `"explain":"2 rows have no review score."`) || !strings.Contains(results["explain_dataset"], `"findings":[`) {
		t.Fatalf("finding results = %v %v", results["list_findings"], results["explain_dataset"])
	}
	if !strings.Contains(results["list_candidates"], `"champions":{"model":"response-propensity@1"}`) || !strings.Contains(results["explain_candidate"], "It is the champion") {
		t.Fatalf("candidate results = %v %v", results["list_candidates"], results["explain_candidate"])
	}
	if !strings.Contains(results["list_apps"], `"id":"catalog-fill"`) || !strings.Contains(results["explain_app"], `"installedBy":"sub-mia"`) {
		t.Fatalf("app results = %v %v", results["list_apps"], results["explain_app"])
	}
}

func TestDraftProgramRefusesATemplateOfAnAppThatIsNotInstalled(t *testing.T) {
	cs := connectClient(t, newFixtureServer(newFixture(t, "Ord9x01", "mia@example.org")))
	defer cs.Close()
	args := map[string]any{"body": map[string]any{"datasetId": "olist_orders", "template": "catalog-fill"}}
	res, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: "draft_program", Arguments: args})
	if err != nil {
		t.Fatalf("%v", err)
	}
	text, _ := res.Content[0].(*sdk.TextContent)
	if !res.IsError || !strings.Contains(text.Text, "app_not_installed") {
		t.Fatalf("result %v %s", res.IsError, text.Text)
	}
}

func TestClientGetsUnknownToolForWriteTools(t *testing.T) {
	cs := connectClient(t, newFixtureServer(newFixture(t, "Ord9x01", "mia@example.org")))
	defer cs.Close()
	for _, name := range []string{"start_run", "approve_run"} {
		_, err := cs.CallTool(context.Background(), &sdk.CallToolParams{Name: name, Arguments: map[string]any{"id": "x"}})
		var rpc *jsonrpc.Error
		if !errors.As(err, &rpc) || rpc.Code != jsonrpc.CodeInvalidParams || !strings.Contains(rpc.Message, "unknown tool") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestNoToolResultLeaksAPlantedPIIValue(t *testing.T) {
	rapid.Check(t, func(rt *rapid.T) {
		orderID := "Ord9" + rapid.StringMatching(`[a-z0-9]{6}`).Draw(rt, "order")
		email := "pl4nt" + rapid.StringMatching(`[a-z0-9]{5}`).Draw(rt, "user") + "@example.org"
		cs := connectClient(rt, newFixtureServer(newFixture(rt, orderID, email)))
		defer cs.Close()
		for name, text := range callEachTool(rt, cs) {
			if strings.Contains(text, orderID) || strings.Contains(text, email) {
				rt.Fatalf("%s leaks a PII value: %s", name, text)
			}
		}
	})
}
