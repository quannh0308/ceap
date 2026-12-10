package mcp

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"time"

	"github.com/awslabs/aws-lambda-go-api-proxy/core"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/quannh0308/ceap/services/internal/api"
	"github.com/quannh0308/ceap/services/internal/api/gen"
)

const ResultLimit = 64 * 1024

type Result struct {
	Status int
	Body   []byte
}

type Tool struct {
	Name        string
	Operation   string
	Description string
	InputSchema json.RawMessage
	Call        func(ctx context.Context, h gen.StrictServerInterface, args json.RawMessage) (Result, error)
}

type ToolError struct {
	Status  int    `json:"status"`
	Code    string `json:"code"`
	Message string `json:"message"`
}

func NewServer(h gen.StrictServerInterface, tools []Tool, version string, log *slog.Logger) *sdk.Server {
	srv := sdk.NewServer(&sdk.Implementation{Name: "ceap", Version: version}, &sdk.ServerOptions{Logger: log})
	for i := range tools {
		t := tools[i]
		srv.AddTool(&sdk.Tool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema},
			func(ctx context.Context, req *sdk.CallToolRequest) (*sdk.CallToolResult, error) {
				return callTool(ctx, &t, h, req.Params.Arguments, log)
			})
	}
	return srv
}

func callTool(ctx context.Context, t *Tool, h gen.StrictServerInterface, args json.RawMessage, log *slog.Logger) (*sdk.CallToolResult, error) {
	start := time.Now()
	res, err := t.Call(ctx, h, args)
	if err != nil {
		res = Result{Status: http.StatusBadRequest}
	} else if ctx.Err() != nil {
		res = encodeError(ToolError{Status: http.StatusGatewayTimeout, Code: "timeout", Message: "the tool call ran out of time"})
	}
	if res.Status >= http.StatusBadRequest && err == nil {
		res = shapeError(res)
	}
	body, truncated := capResult(res.Body, ResultLimit)
	log.InfoContext(ctx, "mcp_tool_call", "tool", t.Name, "user", readUser(ctx), "argsSha256", hashArgs(args),
		"status", res.Status, "durationMs", time.Since(start).Milliseconds(), "truncated", truncated)
	if err != nil {
		return nil, err
	}
	out := &sdk.CallToolResult{Content: []sdk.Content{&sdk.TextContent{Text: string(body)}}, IsError: res.Status >= http.StatusBadRequest}
	if truncated {
		out.Meta = sdk.Meta{"truncated": true}
	}
	return out, nil
}

func shapeError(res Result) Result {
	var body gen.Error
	if err := json.Unmarshal(res.Body, &body); err != nil || body.Code == "" {
		body = gen.Error{Code: http.StatusText(res.Status), Message: string(res.Body)}
	}
	return encodeError(ToolError{Status: res.Status, Code: body.Code, Message: body.Message})
}

func encodeError(e ToolError) Result {
	body, _ := json.Marshal(e)
	return Result{Status: e.Status, Body: body}
}

func describeError(err error) Result {
	status, body := api.MapError(err)
	return encodeError(ToolError{Status: status, Code: body.Code, Message: body.Message})
}

func recordResponse(visit func(http.ResponseWriter) error) (Result, error) {
	rec := httptest.NewRecorder()
	if err := visit(rec); err != nil {
		return Result{}, fmt.Errorf("encode response: %w", err)
	}
	return Result{Status: rec.Code, Body: rec.Body.Bytes()}, nil
}

func decodeArgs(args json.RawMessage, into any, required ...string) error {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	var present map[string]json.RawMessage
	if err := json.Unmarshal(args, &present); err != nil {
		return invalidParams("arguments must be a JSON object")
	}
	for _, name := range required {
		if v, ok := present[name]; !ok || string(v) == `""` || string(v) == "null" {
			return invalidParams(fmt.Sprintf("argument %s is required", name))
		}
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return invalidParams("invalid arguments: " + err.Error())
	}
	return nil
}

func invalidParams(msg string) error {
	return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: msg}
}

func capResult(body []byte, limit int) ([]byte, bool) {
	if len(body) <= limit {
		return body, false
	}
	n := limit
	for n > 0 {
		out, _ := json.Marshal(map[string]any{"truncated": true, "partial": string(body[:n])})
		if len(out) <= limit {
			return out, true
		}
		n -= len(out) - limit + 16
	}
	return []byte(`{"truncated":true}`), true
}

func hashArgs(args json.RawMessage) string {
	sum := sha256.Sum256(args)
	return hex.EncodeToString(sum[:])
}

func readUser(ctx context.Context) string {
	rc, ok := core.GetAPIGatewayV2ContextFromContext(ctx)
	if !ok || rc.Authorizer == nil || rc.Authorizer.JWT == nil {
		return ""
	}
	claims := rc.Authorizer.JWT.Claims
	for _, key := range []string{"username", "cognito:username", "client_id", "sub"} {
		if claims[key] != "" {
			return claims[key]
		}
	}
	return ""
}
