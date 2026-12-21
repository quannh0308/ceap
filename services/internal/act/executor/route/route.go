package route

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	Kind        = "route"
	ModeWebhook = "webhook"
	ModeMCP     = "mcp"
	Retries     = 3
)

var (
	ErrToolNotAllowed = errors.New("tool_not_allowed")
	ErrDeliveryFailed = errors.New("route delivery failed")
	Backoffs          = []time.Duration{time.Second, 4 * time.Second, 16 * time.Second}
)

type Server struct {
	Name, URL, Token string
}

type ToolResult struct {
	IsError bool
	Text    string
}

type ToolCaller interface {
	ListTools(ctx context.Context, server Server) ([]string, error)
	CallTool(ctx context.Context, server Server, tool string, args map[string]any) (ToolResult, error)
}

type Webhook interface {
	PostWebhook(ctx context.Context, url string, secret, body []byte) (int, error)
}

type Gap struct {
	Program      string `json:"program"`
	RunID        string `json:"runId"`
	ActionID     string `json:"actionId"`
	Subject      string `json:"subject"`
	Reason       string `json:"reason"`
	Rows         string `json:"rows"`
	ExpectedRows string `json:"expectedRows"`
	Message      string `json:"message,omitempty"`
}

type Config struct {
	Mode         string
	URL          string
	Secret       []byte
	Server       Server
	Tool         string
	Arguments    map[string]string
	AllowedTools []string
}

type Senders struct {
	Webhook Webhook
	Tools   ToolCaller
	Sleep   func(ctx context.Context, d time.Duration) error
}

func RenderArguments(tmpl map[string]string, g Gap) map[string]any {
	r := strings.NewReplacer(
		"{{subject}}", g.Subject, "{{reason}}", g.Reason, "{{rows}}", g.Rows, "{{expected_rows}}", g.ExpectedRows,
	)
	out := make(map[string]any, len(tmpl))
	for k, v := range tmpl {
		out[k] = r.Replace(v)
	}
	return out
}

func DeliverGap(ctx context.Context, cfg Config, g Gap, s Senders) error {
	send, err := buildSend(cfg, g, s)
	if err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		err := send(ctx)
		if err == nil {
			return nil
		}
		if attempt >= Retries {
			return fmt.Errorf("route %s after %d retries: %w: %w", g.Subject, Retries, ErrDeliveryFailed, err)
		}
		if err := s.Sleep(ctx, Backoffs[attempt]); err != nil {
			return err
		}
	}
}

func buildSend(cfg Config, g Gap, s Senders) (func(context.Context) error, error) {
	if cfg.Mode == ModeWebhook {
		body, err := json.Marshal(g)
		if err != nil {
			return nil, fmt.Errorf("encode gap %s: %w", g.Subject, err)
		}
		return func(ctx context.Context) error { return postGap(ctx, s.Webhook, cfg, body) }, nil
	}
	if !slices.Contains(cfg.AllowedTools, cfg.Tool) {
		return nil, fmt.Errorf("tool %s on %s: %w", cfg.Tool, cfg.Server.Name, ErrToolNotAllowed)
	}
	args := RenderArguments(cfg.Arguments, g)
	return func(ctx context.Context) error {
		res, err := s.Tools.CallTool(ctx, cfg.Server, cfg.Tool, args)
		if err == nil && res.IsError {
			err = fmt.Errorf("tool %s answered an error: %s", cfg.Tool, res.Text)
		}
		return err
	}, nil
}

func postGap(ctx context.Context, w Webhook, cfg Config, body []byte) error {
	status, err := w.PostWebhook(ctx, cfg.URL, cfg.Secret, body)
	if err != nil {
		return err
	}
	if status >= http.StatusMultipleChoices {
		return fmt.Errorf("webhook answered %d", status)
	}
	return nil
}
