package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

var writeNow = time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)

type writeTokens struct{ tokens map[string]*api.ApprovalToken }

func (w *writeTokens) PutToken(_ context.Context, t api.ApprovalToken) error {
	w.tokens[t.ID] = &t
	return nil
}

func (w *writeTokens) ListTokens(context.Context, string) ([]api.ApprovalToken, error) {
	return nil, nil
}

func (w *writeTokens) RevokeToken(context.Context, string, string) error { return nil }

func (w *writeTokens) UseToken(_ context.Context, id string, hash []byte, scope api.TokenScope, now time.Time) (api.ApprovalToken, error) {
	t, ok := w.tokens[id]
	if !ok || !api.AcceptsUse(t, hash, scope, now) {
		return api.ApprovalToken{}, errors.New("condition failed")
	}
	t.UsesLeft--
	return *t, nil
}

type writeApprovers map[string]bool

func (a writeApprovers) IsApprover(_ context.Context, programID, person string) (bool, error) {
	return a[programID+"/"+person], nil
}

type writeHandler struct {
	gen.StrictServerInterface
	via, decision string
	runErr        error
}

func (w *writeHandler) GetRun(_ context.Context, req gen.GetRunRequestObject) (gen.GetRunResponseObject, error) {
	if w.runErr != nil {
		return nil, w.runErr
	}
	return gen.GetRun200JSONResponse{RunId: req.Id, ProgramId: "review-request", Status: "awaiting_approval"}, nil
}

func (w *writeHandler) PostProgramRun(ctx context.Context, _ gen.PostProgramRunRequestObject) (gen.PostProgramRunResponseObject, error) {
	w.via = api.ReadActingVia(ctx)
	return gen.PostProgramRun201JSONResponse{RunId: "r-1", Status: "awaiting_approval"}, nil
}

func (w *writeHandler) PostRunApproval(ctx context.Context, req gen.PostRunApprovalRequestObject) (gen.PostRunApprovalResponseObject, error) {
	w.via = api.ReadActingVia(ctx)
	if req.Body.Decision != nil {
		w.decision = string(*req.Body.Decision)
	}
	return gen.PostRunApproval200JSONResponse{RunId: req.Id, Status: "running", ApprovedBy: "ana", ApprovedAt: writeNow}, nil
}

func issueWriteToken(t *testing.T, tools ...string) (deps WriteDeps, secret, id string) {
	t.Helper()
	tokens, approvers := &writeTokens{tokens: map[string]*api.ApprovalToken{}}, writeApprovers{"review-request/ana": true}
	req := api.TokenRequest{ProgramID: "review-request", Tools: tools, Uses: 1, ExpiresInHours: 1}
	tok, secret, err := api.IssueToken(context.Background(), tokens, approvers, req, "ana", writeNow)
	if err != nil {
		t.Fatal(err)
	}
	return WriteDeps{Tokens: tokens, Approvers: approvers, Now: func() time.Time { return writeNow }}, secret, tok.ID
}

func callWrite(t *testing.T, tool Tool, h gen.StrictServerInterface, args string) Result {
	t.Helper()
	res, err := tool.Call(context.Background(), h, json.RawMessage(args))
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestStartRunUsesTheTokenOnceAndActsAsTheGranter(t *testing.T) {
	deps, secret, id := issueWriteToken(t, api.ToolStartRun)
	h := &writeHandler{}
	tool := WriteTools(deps)[0]
	res := callWrite(t, tool, h, `{"programId":"review-request","approvalToken":"`+secret+`"}`)
	if res.Status != http.StatusCreated || h.via != "token:"+id {
		t.Fatalf("status = %d, via = %q, body = %s", res.Status, h.via, res.Body)
	}
	again := callWrite(t, tool, h, `{"programId":"review-request","approvalToken":"`+secret+`"}`)
	if again.Status != http.StatusForbidden || !strings.Contains(string(again.Body), "approval_required") {
		t.Fatalf("second call = %d %s", again.Status, again.Body)
	}
}

func TestApproveRunChecksTheRunProgramAndTool(t *testing.T) {
	deps, secret, id := issueWriteToken(t, api.ToolApproveRun)
	h := &writeHandler{}
	tool := WriteTools(deps)[1]
	res := callWrite(t, tool, h, `{"runId":"r-1","decision":"reject","approvalToken":"`+secret+`"}`)
	if res.Status != http.StatusOK || h.via != "token:"+id || h.decision != "reject" {
		t.Fatalf("status = %d via = %q decision = %q", res.Status, h.via, h.decision)
	}
}

func TestWriteToolsRefuseMissingWrongAndOutOfScopeTokens(t *testing.T) {
	deps, secret, _ := issueWriteToken(t, api.ToolApproveRun)
	tools := WriteTools(deps)
	h := &writeHandler{}
	for _, args := range []string{
		`{"programId":"review-request","approvalToken":"` + secret + `"}`,
		`{"programId":"review-request","approvalToken":"ceap_at_tk_x.bad"}`,
		`{"programId":"catalog-fill","approvalToken":"` + secret + `"}`,
	} {
		if res := callWrite(t, tools[0], h, args); res.Status != http.StatusForbidden {
			t.Fatalf("%s: status = %d", args, res.Status)
		}
	}
	if _, err := tools[1].Call(context.Background(), h, json.RawMessage(`{"runId":"r-1"}`)); err == nil {
		t.Fatal("a missing approvalToken must be invalid params")
	}
	h.runErr = api.ErrTokenNotFound
	if res := callWrite(t, tools[1], h, `{"runId":"r-1","approvalToken":"`+secret+`"}`); res.Status != http.StatusNotFound {
		t.Fatalf("missing run: status = %d", res.Status)
	}
}
