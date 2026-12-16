package mcp

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/quannh0308/ceap/services/internal/platform/api"
	"github.com/quannh0308/ceap/services/internal/platform/api/gen"
)

type WriteDeps struct {
	Tokens    api.TokenStore
	Approvers api.ApproverCheck
	Now       func() time.Time
}

var approvalRequired = encodeError(ToolError{Status: http.StatusForbidden, Code: "approval_required", Message: "a valid approval token for this program and tool is required"})

func (d WriteDeps) authorize(ctx context.Context, secret, programID, tool string) (context.Context, bool) {
	t, err := api.VerifyApproval(ctx, d.Tokens, d.Approvers, secret, programID, tool, d.Now())
	if err != nil {
		return ctx, false
	}
	return api.WithActingPerson(ctx, t.Granter, "token:"+t.ID), true
}

func startRunTool(d WriteDeps) Tool {
	return Tool{
		Name:        api.ToolStartRun,
		Operation:   "PostProgramRun",
		Description: "Start a live run of a program on behalf of the person who granted the approval token",
		InputSchema: json.RawMessage(`{"additionalProperties":false,"properties":{"programId":{"type":"string"},"approvalToken":{"type":"string"}},"required":["programId","approvalToken"],"type":"object"}`),
		Call: func(ctx context.Context, h gen.StrictServerInterface, args json.RawMessage) (Result, error) {
			var in struct {
				ProgramID     string `json:"programId"`
				ApprovalToken string `json:"approvalToken"`
			}
			if err := decodeArgs(args, &in, "programId", "approvalToken"); err != nil {
				return Result{}, err
			}
			acting, ok := d.authorize(ctx, in.ApprovalToken, in.ProgramID, api.ToolStartRun)
			if !ok {
				return approvalRequired, nil
			}
			resp, err := h.PostProgramRun(acting, gen.PostProgramRunRequestObject{Id: in.ProgramID, Body: &gen.PreviewRequest{}})
			if err != nil {
				return describeError(err), nil
			}
			return recordResponse(resp.VisitPostProgramRunResponse)
		},
	}
}

func readRunProgram(ctx context.Context, h gen.StrictServerInterface, runID string) (string, error) {
	resp, err := h.GetRun(ctx, gen.GetRunRequestObject{Id: runID})
	if err != nil {
		return "", err
	}
	run, ok := resp.(gen.GetRun200JSONResponse)
	if !ok {
		return "", api.ErrApprovalRequired
	}
	return run.ProgramId, nil
}

func approveRunTool(d WriteDeps) Tool {
	return Tool{
		Name:        api.ToolApproveRun,
		Operation:   "PostRunApproval",
		Description: "Approve or reject a run that awaits approval, on behalf of the person who granted the approval token",
		InputSchema: json.RawMessage(`{"additionalProperties":false,"properties":{"runId":{"type":"string"},"decision":{"enum":["approve","reject"],"type":"string"},"approvalToken":{"type":"string"}},"required":["runId","approvalToken"],"type":"object"}`),
		Call: func(ctx context.Context, h gen.StrictServerInterface, args json.RawMessage) (Result, error) {
			var in struct {
				RunID         string                  `json:"runId"`
				Decision      gen.RunDecisionDecision `json:"decision"`
				ApprovalToken string                  `json:"approvalToken"`
			}
			if err := decodeArgs(args, &in, "runId", "approvalToken"); err != nil {
				return Result{}, err
			}
			programID, err := readRunProgram(ctx, h, in.RunID)
			if err != nil {
				return describeError(err), nil
			}
			acting, ok := d.authorize(ctx, in.ApprovalToken, programID, api.ToolApproveRun)
			if !ok {
				return approvalRequired, nil
			}
			body := &gen.RunDecision{}
			if in.Decision != "" {
				body.Decision = &in.Decision
			}
			resp, err := h.PostRunApproval(acting, gen.PostRunApprovalRequestObject{Id: in.RunID, Body: body})
			if err != nil {
				return describeError(err), nil
			}
			return recordResponse(resp.VisitPostRunApprovalResponse)
		},
	}
}

func WriteTools(d WriteDeps) []Tool {
	if d.Now == nil {
		d.Now = time.Now
	}
	return []Tool{startRunTool(d), approveRunTool(d)}
}
