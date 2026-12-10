//go:build smoke

package smoke

import (
	"context"
	"encoding/csv"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/cloudformation"
	cip "github.com/aws/aws-sdk-go-v2/service/cognitoidentityprovider"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/quannh0308/ceap/services/internal/client"
)

type bearer struct{ token string }

func (b bearer) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	r.Header.Set("Authorization", "Bearer "+b.token)
	return http.DefaultTransport.RoundTrip(r)
}

func connectMCP(ctx context.Context, t *testing.T) *sdk.ClientSession {
	t.Helper()
	stage := requireEnv(t, "CEAP_SMOKE_STAGE")
	user := smokeUser{email: requireEnv(t, "CEAP_SMOKE_EMAIL"), password: requireEnv(t, "CEAP_SMOKE_PASSWORD")}
	cfg, err := awsconfig.LoadDefaultConfig(ctx)
	if err != nil {
		t.Fatal(err)
	}
	endpoint, err := client.ResolveEndpoint(ctx, cloudformation.NewFromConfig(cfg), stage)
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := client.SignIn(ctx, cip.NewFromConfig(cfg), user, endpoint.ClientID)
	if err != nil {
		t.Fatalf("sign in: %s", client.ErrorType(err))
	}
	transport := &sdk.StreamableClientTransport{
		Endpoint: strings.TrimRight(endpoint.APIURL, "/") + "/mcp", HTTPClient: &http.Client{Transport: bearer{token: tokens.IDToken}},
	}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "ceap-smoke", Version: "1"}, nil).Connect(ctx, transport, nil)
	if err != nil {
		t.Fatal(err)
	}
	return cs
}

func readFixturePII(t *testing.T) []string {
	t.Helper()
	f, err := os.Open(contactsFixture)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	rows, err := csv.NewReader(f).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	var values []string
	for _, row := range rows[1:] {
		values = append(values, row[1:]...)
	}
	return values
}

func callMCPTool(ctx context.Context, t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) string {
	t.Helper()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text, _ := res.Content[0].(*sdk.TextContent)
	if res.IsError {
		t.Fatalf("%s failed: %s", name, text.Text)
	}
	return text.Text
}

func TestMCPToolsOverHTTP(t *testing.T) {
	ctx := context.Background()
	api := signInAPI(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	ordersID, contactsID, programID := "smoke_mcp_orders_"+stamp, "smoke_mcp_contacts_"+stamp, "smoke-mcp-"+stamp
	confirmOrdersDataset(ctx, t, api, ordersID)
	uploadFixture(ctx, t, api, contactsID, contactsFixture)
	createReviewRequest(ctx, t, api, ordersID, programID)
	connectEmail(ctx, t, api, programID, contactsID)
	run := startApprovedLiveRun(ctx, t, api, programID)
	actionID := queryFirst(ctx, t, executedAskQuery, run.RunId)
	cs := connectMCP(ctx, t)
	defer cs.Close()
	listed, err := cs.ListTools(ctx, nil)
	if err != nil || len(listed.Tools) != 6 {
		t.Fatalf("tools = %+v err = %v", listed, err)
	}
	results := []string{
		callMCPTool(ctx, t, cs, "explain_dataset", map[string]any{"id": contactsID, "query": map[string]any{"include": "profile"}}),
		callMCPTool(ctx, t, cs, "list_gaps", map[string]any{"id": run.RunId, "query": map[string]any{"include": "gaps", "limit": 100}}),
		callMCPTool(ctx, t, cs, "draft_program", map[string]any{"body": map[string]any{"datasetId": ordersID, "template": "review-request"}}),
		callMCPTool(ctx, t, cs, "preview_actions", map[string]any{"id": programID}),
		callMCPTool(ctx, t, cs, "explain_action", map[string]any{"runId": run.RunId, "actionId": actionID}),
		callMCPTool(ctx, t, cs, "get_readout", map[string]any{"id": programID}),
	}
	for _, value := range readFixturePII(t) {
		for i, text := range results {
			if strings.Contains(text, value) {
				t.Fatalf("result %d leaks the fixture value %q", i, value)
			}
		}
	}
}
