//go:build smoke

package smoke

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/quannh0308/ceap/services/internal/platform/client"
	"github.com/quannh0308/ceap/services/internal/platform/client/gen"
)

func newTokenClient(ctx context.Context, t *testing.T) *gen.ClientWithResponses {
	t.Helper()
	endpoint, tokens := signInSmoke(ctx, t)
	c, err := gen.NewClientWithResponses(endpoint.APIURL, gen.WithHTTPClient(&http.Client{Transport: bearer{token: tokens.IDToken}}))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func issueSmokeToken(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, programID string) gen.TokenIssued {
	t.Helper()
	label := "smoke"
	resp, err := c.PostTokensWithResponse(ctx, gen.TokenRequest{
		ProgramId: programID, Tools: []gen.TokenRequestTools{gen.StartRun}, Uses: 1, ExpiresInHours: 1, Label: &label,
	})
	if err != nil || resp.JSON201 == nil || resp.JSON201.Secret == "" {
		t.Fatalf("issue token: %v %s", err, resp.Body)
	}
	return *resp.JSON201
}

func callMCPToolResult(ctx context.Context, t *testing.T, cs *sdk.ClientSession, name string, args map[string]any) (string, bool) {
	t.Helper()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text, _ := res.Content[0].(*sdk.TextContent)
	return text.Text, res.IsError
}

func checkTokenListHidesSecrets(ctx context.Context, t *testing.T, c *gen.ClientWithResponses, issued gen.TokenIssued) {
	t.Helper()
	listed, err := c.ListTokensWithResponse(ctx)
	if err != nil || listed.JSON200 == nil || strings.Contains(string(listed.Body), issued.Secret) {
		t.Fatalf("list tokens: %v %s", err, listed.Body)
	}
	deleted, err := c.DeleteTokenWithResponse(ctx, issued.Id)
	if err != nil || deleted.StatusCode() != http.StatusNoContent {
		t.Fatalf("revoke token: %v %d", err, deleted.StatusCode())
	}
}

func nameSmokeUserApprover(ctx context.Context, t *testing.T, api *client.API, programID string) {
	t.Helper()
	approvers := []string{requireEnv(t, "CEAP_SMOKE_EMAIL")}
	req := gen.ExecutorConfigRequest{Ask: &gen.AskConfigRequest{Approvers: &approvers}}
	if _, err := api.ConnectAsk(ctx, programID, req); err != nil {
		t.Fatalf("name the smoke user as approver of %s: %v", programID, err)
	}
}

func TestApprovalTokenStartsOneRunOverMCP(t *testing.T) {
	ctx := context.Background()
	api, tokens := signInAPI(ctx, t), newTokenClient(ctx, t)
	stamp := time.Now().UTC().Format("200601021504")
	ordersID, programID := "smoke_token_orders_"+stamp, "smoke-token-"+stamp
	confirmOrdersDataset(ctx, t, api, ordersID)
	createReviewRequest(ctx, t, api, ordersID, programID)
	nameSmokeUserApprover(ctx, t, api, programID)
	issued := issueSmokeToken(ctx, t, tokens, programID)
	cs := connectMCP(ctx, t)
	defer cs.Close()
	args := map[string]any{"programId": programID, "approvalToken": issued.Secret}
	if text, failed := callMCPToolResult(ctx, t, cs, "start_run", args); failed || !strings.Contains(text, "awaiting_approval") {
		t.Fatalf("first start_run: %s", text)
	}
	if text, failed := callMCPToolResult(ctx, t, cs, "start_run", args); !failed || !strings.Contains(text, "approval_required") {
		t.Fatalf("a used-up token started a run: %s", text)
	}
	args["approvalToken"] = issued.Secret + "x"
	if text, failed := callMCPToolResult(ctx, t, cs, "start_run", args); !failed || !strings.Contains(text, "approval_required") {
		t.Fatalf("a wrong secret started a run: %s", text)
	}
	checkTokenListHidesSecrets(ctx, t, tokens, issued)
}
