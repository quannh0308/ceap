package route

import (
	"context"
	"fmt"
	"net/http"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

type MCPClient struct {
	HTTP    *http.Client
	Version string
}

type bearer struct {
	token string
	next  http.RoundTripper
}

func (b bearer) RoundTrip(req *http.Request) (*http.Response, error) {
	out := req.Clone(req.Context())
	if b.token != "" {
		out.Header.Set("Authorization", "Bearer "+b.token)
	}
	return b.next.RoundTrip(out)
}

func (c MCPClient) connect(ctx context.Context, server Server) (*sdk.ClientSession, error) {
	next := http.DefaultTransport
	if c.HTTP != nil && c.HTTP.Transport != nil {
		next = c.HTTP.Transport
	}
	client := &http.Client{Transport: bearer{token: server.Token, next: next}}
	if c.HTTP != nil {
		client.Timeout = c.HTTP.Timeout
	}
	transport := &sdk.StreamableClientTransport{Endpoint: server.URL, HTTPClient: client}
	cs, err := sdk.NewClient(&sdk.Implementation{Name: "ceap", Version: c.Version}, nil).Connect(ctx, transport, nil)
	if err != nil {
		return nil, fmt.Errorf("connect to mcp server %s: %w", server.Name, err)
	}
	return cs, nil
}

func (c MCPClient) ListTools(ctx context.Context, server Server) ([]string, error) {
	cs, err := c.connect(ctx, server)
	if err != nil {
		return nil, err
	}
	defer cs.Close()
	var names []string
	for tool, err := range cs.Tools(ctx, nil) {
		if err != nil {
			return nil, fmt.Errorf("list tools of %s: %w", server.Name, err)
		}
		names = append(names, tool.Name)
	}
	return names, nil
}

func (c MCPClient) CallTool(ctx context.Context, server Server, tool string, args map[string]any) (ToolResult, error) {
	cs, err := c.connect(ctx, server)
	if err != nil {
		return ToolResult{}, err
	}
	defer cs.Close()
	res, err := cs.CallTool(ctx, &sdk.CallToolParams{Name: tool, Arguments: args})
	if err != nil {
		return ToolResult{}, fmt.Errorf("call %s on %s: %w", tool, server.Name, err)
	}
	out := ToolResult{IsError: res.IsError}
	if len(res.Content) > 0 {
		if text, ok := res.Content[0].(*sdk.TextContent); ok {
			out.Text = text.Text
		}
	}
	return out, nil
}
